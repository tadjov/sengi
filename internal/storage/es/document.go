package es

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/elastic/go-elasticsearch/v9/typedapi/types"
	"github.com/elastic/go-elasticsearch/v9/typedapi/types/enums/densevectorindexoptionstype"
	"github.com/elastic/go-elasticsearch/v9/typedapi/types/enums/densevectorsimilarity"
	"github.com/elastic/go-elasticsearch/v9/typedapi/types/enums/snowballlanguage"
	"github.com/google/uuid"
	"github.com/tadjov/sengi/internal/embedding"
	"github.com/tadjov/sengi/internal/storage"
	"github.com/tadjov/sengi/internal/types/document"
	"github.com/tadjov/sengi/internal/types/language"
)

// ArticleDocument omits the embedding fields, which the embedder writes.
type ArticleDocument struct {
	ID              string            `json:"id"`
	URL             string            `json:"url"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Content         string            `json:"content"`
	PublishedAt     *time.Time        `json:"published_at"`
	Language        string            `json:"language"`
	PublisherDomain string            `json:"publisher_domain"`
	Metadata        document.Metadata `json:"metadata"`
}

// optionalTime maps the zero time to an absent value on the wire, so the API
// never reports a year-1 publication date.
func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (d ArticleDocument) toArticle() (document.Article, error) {
	id, err := uuid.Parse(d.ID)
	if err != nil {
		return document.Article{}, fmt.Errorf("parse article id %q: %w", d.ID, err)
	}
	article := document.Article{
		ID:              id,
		URL:             d.URL,
		Title:           d.Title,
		Description:     d.Description,
		Content:         d.Content,
		Language:        language.Code(d.Language),
		PublisherDomain: d.PublisherDomain,
		Metadata:        d.Metadata,
	}
	if d.PublishedAt != nil {
		article.PublishedAt = *d.PublishedAt
	}
	return article, nil
}

func decodeArticle(source json.RawMessage) (document.Article, error) {
	var doc ArticleDocument
	if err := json.Unmarshal(source, &doc); err != nil {
		return document.Article{}, fmt.Errorf("unmarshal article document: %w", err)
	}
	article, err := doc.toArticle()
	if err != nil {
		return document.Article{}, err
	}
	return article, nil
}

// BM25 parameters match tiger's bm25 index. They redefine the index's default
// similarity, since combined_fields refuses fields with a per-field one.
const (
	defaultSimilarity = "default"
	bm25K1            = 1.2
	bm25B             = 0.75
)

type IndexBuilder struct{}

func NewIndexBuilder() *IndexBuilder {
	return &IndexBuilder{}
}

func (b *IndexBuilder) mapToESDocument(article document.Article) (ArticleDocument, error) {
	if article.ID == uuid.Nil {
		article.ID = uuid.New()
	}
	if _, err := language.Parse(string(article.Language)); err != nil {
		return ArticleDocument{}, fmt.Errorf("article %s: %w", article.ID, err)
	}
	return newArticleDocument(article), nil
}

func newArticleDocument(article document.Article) ArticleDocument {
	return ArticleDocument{
		ID:              article.ID.String(),
		URL:             article.URL,
		Title:           article.Title,
		Description:     article.Description,
		Content:         article.Content,
		PublishedAt:     optionalTime(article.PublishedAt),
		Language:        string(article.Language),
		PublisherDomain: article.PublisherDomain,
		Metadata:        article.Metadata,
	}
}

// The analyzer is Elasticsearch's built-in english chain with Snowball in place of Porter, so the
// stemmer matches the other engines while tokenizer and stopwords stay Elasticsearch's own.
// The plain analyzer is the same chain without the stemmer.
func (b *IndexBuilder) buildSettings() types.IndexSettings {
	shards, replicas, maxResultWindow := "1", "0", 10001
	k1, lengthNormalization := types.Float64(bm25K1), types.Float64(bm25B)
	english, possessiveEnglish := snowballlanguage.English, "possessive_english"
	analysis := language.English.Analysis()
	return types.IndexSettings{
		NumberOfShards:   &shards,
		NumberOfReplicas: &replicas,
		MaxResultWindow:  &maxResultWindow,
		Similarity: map[string]types.SettingsSimilarity{
			defaultSimilarity: types.SettingsSimilarityBm25{Type: "BM25", K1: &k1, B: &lengthNormalization},
		},
		Analysis: &types.IndexSettingsAnalysis{
			Analyzer: map[string]types.Analyzer{
				analysis.ElasticsearchAnalyzer: types.CustomAnalyzer{
					Tokenizer: "standard",
					Filter:    []string{"english_possessive", "lowercase", "english_stop", "english_snowball"},
				},
				analysis.ElasticsearchPlainAnalyzer: types.CustomAnalyzer{
					Tokenizer: "standard",
					Filter:    []string{"english_possessive", "lowercase", "english_stop"},
				},
			},
			Filter: map[string]types.TokenFilter{
				"english_possessive": types.StemmerTokenFilter{Language: &possessiveEnglish},
				"english_stop":       types.StopTokenFilter{Stopwords: "_english_"},
				"english_snowball":   types.SnowballTokenFilter{Language: &english},
			},
		},
	}
}

func (b *IndexBuilder) buildMapping(analysis language.Analysis) types.TypeMapping {
	title := searchedTextProperty(analysis)
	title.Fields["keyword"] = types.NewKeywordProperty()
	return types.TypeMapping{
		Properties: map[string]types.Property{
			"id":               types.NewKeywordProperty(),
			"url":              types.NewKeywordProperty(),
			"title":            title,
			"description":      searchedTextProperty(analysis),
			"content":          searchedTextProperty(analysis),
			"published_at":     types.NewDateProperty(),
			"language":         types.NewKeywordProperty(),
			"publisher_domain": types.NewKeywordProperty(),
			"metadata":         storedOnlyObject(),
			// Document embedding lives on the article doc (see embedder.go).
			"embedding":       b.denseVectorProperty(),
			"embedding_model": types.NewKeywordProperty(),
		},
	}
}

// storedOnlyObject is unmapped, so a new metadata key never grows the mapping.
func storedOnlyObject() *types.ObjectProperty {
	p := types.NewObjectProperty()
	enabled := false
	p.Enabled = &enabled
	return p
}

// denseVectorProperty defines the kNN-searchable embedding field. The Qwen
// vectors are L2-normalised, so cosine similarity is the right metric.
// index_options is declared because an unset one is neither shared with pgvector
// nor echoed back in _mapping.
func (b *IndexBuilder) denseVectorProperty() *types.DenseVectorProperty {
	p := types.NewDenseVectorProperty()
	dims := embedding.DefaultDim
	indexed := true
	sim := densevectorsimilarity.Cosine
	m := storage.HNSWM
	efConstruction := storage.HNSWEfConstruction
	p.Dims = &dims
	p.Index = &indexed
	p.Similarity = &sim
	p.IndexOptions = &types.DenseVectorIndexOptions{
		Type:           densevectorindexoptionstype.Hnsw,
		M:              &m,
		EfConstruction: &efConstruction,
	}
	return p
}

// searchedTextProperty is a stemmed text field with its unstemmed twin as the
// plain multi-field, which fuzzy search matches a word as typed against.
func searchedTextProperty(analysis language.Analysis) *types.TextProperty {
	plain := types.NewTextProperty()
	plain.Analyzer = &analysis.ElasticsearchPlainAnalyzer
	stemmed := types.NewTextProperty()
	stemmed.Analyzer = &analysis.ElasticsearchAnalyzer
	stemmed.Fields = map[string]types.Property{"plain": plain}
	return stemmed
}
