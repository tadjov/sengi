package es

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/elastic/go-elasticsearch/v9/typedapi/types"
	"github.com/tadjov/sengi/internal/testcontainer"
	"github.com/tadjov/sengi/internal/types/document"
	"github.com/tadjov/sengi/internal/types/language"
)

func TestUnstemmedTwins_LeaveStemmedScoresAsTheyWere(t *testing.T) {
	ctx := context.Background()
	container := testcontainer.NewESContainer(ctx, t)
	articles := weaponsArticles()
	withTwins := ClientConfig{Addresses: []string{container.Address}, IndexName: "articles_with_twins_test"}
	seedIndex(t, withTwins, articles, nil)
	refreshIndex(t, withTwins)
	pilot := ClientConfig{Addresses: []string{container.Address}, IndexName: "articles_stemmed_only_test"}
	seedStemmedOnlyIndex(t, pilot, articles)

	queries := map[string]string{
		"exact, every word across the fields": `{"combined_fields": {"query": "chemical weapons", "fields": ["title^3", "description^2", "content"], "operator": "and"}}`,
		"fuzzy on the stemmed fields": `{"bool": {"must": [
			{"multi_match": {"query": "chemicl", "fields": ["title^3", "description^2", "content"], "fuzziness": "AUTO", "max_expansions": 50, "fuzzy_transpositions": true}},
			{"multi_match": {"query": "wepons", "fields": ["title^3", "description^2", "content"], "fuzziness": "AUTO", "max_expansions": 50, "fuzzy_transpositions": true}}]}}`,
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			want := scores(t, pilot, query)
			got := scores(t, withTwins, query)

			if len(want) == 0 {
				t.Fatalf("the index without twins matched nothing")
			}
			if !maps.Equal(want, got) {
				t.Errorf("scores with the twins = %v, want those of the index without them %v", got, want)
			}
		})
	}
}

func TestUnstemmedTwins_DifferFromTheirFieldsOnlyByTheStemmer(t *testing.T) {
	container := testcontainer.NewESContainer(context.Background(), t)
	cfg := ClientConfig{Addresses: []string{container.Address}, IndexName: "articles_twin_analysis_test"}
	createEmptyIndex(t, cfg)

	for field, want := range map[string][]string{
		"title":       {"inspector", "chemic", "weapon"},
		"title.plain": {"inspector", "chemical", "weapons"},
	} {
		var analysed struct {
			Tokens []struct {
				Token string `json:"token"`
			} `json:"tokens"`
		}
		body := fmt.Sprintf(`{"field": %q, "text": "The Inspector's chemical WEAPONS"}`, field)
		sendJSON(t, http.MethodPost, cfg.Addresses[0]+"/"+cfg.IndexName+"/_analyze", body, &analysed)

		var got []string
		for _, token := range analysed.Tokens {
			got = append(got, token.Token)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s tokens = %v, want %v", field, got, want)
		}
	}
}

// seedStemmedOnlyIndex builds the index the fuzzy pilot ran on, before the unstemmed twins.
func seedStemmedOnlyIndex(t *testing.T, cfg ClientConfig, articles []document.Article) {
	t.Helper()
	ctx := context.Background()
	client := newTestClient(t, cfg)
	builder := NewIndexBuilder()
	settings := builder.buildSettings()
	mappings := builder.buildMapping(language.English.Analysis())
	for _, property := range mappings.Properties {
		if text, ok := property.(*types.TextProperty); ok {
			delete(text.Fields, "plain")
		}
	}
	if _, err := client.typed.Indices.Create(cfg.IndexName).Settings(&settings).Mappings(&mappings).Do(ctx); err != nil {
		t.Fatalf("create index %s: %v", cfg.IndexName, err)
	}
	for _, article := range articles {
		if _, err := client.typed.Index(cfg.IndexName).Id(article.ID.String()).Document(newArticleDocument(article)).Do(ctx); err != nil {
			t.Fatalf("index %s into %s: %v", article.ID, cfg.IndexName, err)
		}
	}
	refreshIndex(t, cfg)
}

func scores(t *testing.T, cfg ClientConfig, query string) map[string]float64 {
	t.Helper()
	var found struct {
		Hits struct {
			Hits []struct {
				ID    string  `json:"_id"`
				Score float64 `json:"_score"`
			} `json:"hits"`
		} `json:"hits"`
	}
	sendJSON(t, http.MethodPost, cfg.Addresses[0]+"/"+cfg.IndexName+"/_search", fmt.Sprintf(`{"query": %s, "_source": false}`, query), &found)
	scored := make(map[string]float64, len(found.Hits.Hits))
	for _, hit := range found.Hits.Hits {
		scored[hit.ID] = hit.Score
	}
	return scored
}

func weaponsArticles() []document.Article {
	texts := []struct{ title, description, content string }{
		{"Chemical weapons used in Syria", "Inspectors confirm the attack", "The watchdog found chemical weapons were used."},
		{"Chemicals plant reopens", "A weapon of the trade", "The chemical maker resumed work after the weapons inspection."},
		{"Weapons talks stall", "No deal on chemicals", "Negotiators left without an agreement."},
		{"Storm hits the coast", "Thousands without power", "The storm made landfall overnight."},
	}
	articles := make([]document.Article, len(texts))
	for i, text := range texts {
		url := fmt.Sprintf("https://example.com/weapons/%d", i)
		articles[i] = document.Article{
			ID:              document.DeriveArticleID(url),
			URL:             url,
			Title:           text.title,
			Description:     text.description,
			Content:         text.content,
			Language:        language.English,
			PublisherDomain: "example.com",
		}
	}
	return articles
}
