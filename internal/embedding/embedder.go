package embedding

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/tadjov/sengi/internal/types/document"
)

// DefaultDim is the width the engines store and search vectors at.
const DefaultDim = 512

// DefaultBatchSize is the default number of articles a caller passes to each EmbedDocuments call.
const DefaultBatchSize = 64

// Embedder slices every vector to its width, L2-normalises it, and tags it model@dim.
type Embedder struct {
	model           string
	dim             int
	documentOptions map[string]any

	client Client
}

type Vec struct {
	Embedding []float32
	Model     string
	ID        uuid.UUID
}

type Options struct {
	// Model defaults to DefaultModel when empty.
	Model string
	// Dim defaults to DefaultDim when zero.
	Dim int
	// DocumentOptions are model options sent with every EmbedDocuments request, such as Ollama's num_ctx.
	DocumentOptions map[string]any
}

func NewEmbedder(client Client, opts Options) *Embedder {
	return &Embedder{
		model:           cmp.Or(opts.Model, DefaultModel),
		dim:             cmp.Or(opts.Dim, DefaultDim),
		documentOptions: opts.DocumentOptions,
		client:          client,
	}
}

// Model returns the model@dim tag, e.g. qwen3-embedding:0.6b@1024.
func (e *Embedder) Model() string {
	return Tag(e.model, e.dim)
}

// Tag names a model's vectors at a width, e.g. qwen3-embedding:0.6b@1024.
func Tag(model string, dim int) string {
	return fmt.Sprintf("%s@%d", model, dim)
}

// ParseTag splits a tag Tag wrote back into its model and width.
func ParseTag(tag string) (model string, dim int, err error) {
	at := strings.LastIndex(tag, "@")
	if at <= 0 {
		return "", 0, fmt.Errorf("model tag %q is not model@dim", tag)
	}
	dim, err = strconv.Atoi(tag[at+1:])
	if err != nil || dim <= 0 {
		return "", 0, fmt.Errorf("model tag %q does not end in a positive width", tag)
	}
	return tag[:at], dim, nil
}

func (e *Embedder) fit(raw []float32) ([]float32, error) {
	fitted, err := Truncate(raw, e.dim)
	if err != nil {
		return nil, fmt.Errorf("model %s: %w", e.model, err)
	}
	return fitted, nil
}

func (e *Embedder) EmbedQuery(ctx context.Context, query string) (*Vec, error) {
	task := "Given a web search, retrieve all relevant news documents"
	instruct := wrapWithInstruct(
		task,
		strings.TrimSpace(query),
	)

	slog.Debug("embedding query with instruct", "task", task, "query", query)

	embed, err := e.client.Generate(ctx, Request{
		Model:  e.model,
		Prompt: instruct,
	})
	if err != nil {
		return nil, err
	}

	fitted, err := e.fit(embed.Embedding)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	return &Vec{
		Embedding: fitted,
		Model:     e.Model(),
		ID:        uuid.Nil,
	}, nil
}

func wrapWithInstruct(task, query string) string {
	return fmt.Sprintf("Instruct: %s\nQuery:%s", task, query)
}

// EmbedDocuments embeds every article's lead in one request, so the caller sizes the batch.
// It returns one vector per article, in order, and refuses an article without a lead before sending anything.
func (e *Embedder) EmbedDocuments(ctx context.Context, articles []document.Article) ([]Vec, error) {
	leads := make([]string, len(articles))
	for i, article := range articles {
		leads[i] = article.Lead()
		if leads[i] == "" {
			return nil, fmt.Errorf("article %s has no title or description to embed", article.ID)
		}
	}
	resp, err := e.client.GenerateBatch(ctx, BatchRequest{Model: e.model, Prompts: leads, Options: e.documentOptions})
	if err != nil {
		return nil, fmt.Errorf("embed the batch from article %s: %w", articles[0].ID, err)
	}
	if len(resp.Embeddings) != len(articles) {
		return nil, fmt.Errorf("embed the batch from article %s: model %s returned %d vectors for %d articles",
			articles[0].ID, e.model, len(resp.Embeddings), len(articles))
	}
	vecs := make([]Vec, len(articles))
	for i, raw := range resp.Embeddings {
		fitted, err := e.fit(raw)
		if err != nil {
			return nil, fmt.Errorf("embed article %s: %w", articles[i].ID, err)
		}
		vecs[i] = Vec{Embedding: fitted, Model: e.Model(), ID: articles[i].ID}
	}
	return vecs, nil
}
