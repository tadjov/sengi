package judgment

import (
	"context"
	"fmt"

	"github.com/tadjov/sengi/internal/bench/meta"
)

// The output budget leaves room for adaptive thinking at any effort before the
// JSON grade, and stays under the ~21,333 max_tokens the CLI's SDK sends
// without streaming.
const llmMaxOutputTokens = 16000

// LLMStrategy owns the rubric and the reply parsing, so grades are comparable
// whichever LLMProvider reaches the model.
type LLMStrategy struct {
	provider     LLMProvider
	contentRunes int
}

func NewLLMStrategy(opts StrategyOptions) (*LLMStrategy, error) {
	p, err := newProvider(opts.Provider, opts)
	if err != nil {
		return nil, err
	}
	return &LLMStrategy{provider: p, contentRunes: opts.ContentRunes}, nil
}

// Describe names the provider's resolved model id, never an alias.
func (s *LLMStrategy) Describe() meta.Judge {
	judge := meta.Judge{
		Strategy:        string(StrategyLLM),
		Provider:        string(s.provider.Name()),
		Model:           s.provider.Model(),
		PromptVersion:   PromptVersion,
		GateVersion:     gateVersion,
		Effort:          string(s.provider.Effort()),
		MaxOutputTokens: llmMaxOutputTokens,
		Invocation:      s.provider.Invocation(),
		ContentRunes:    s.contentRunes,
	}
	if annotator, ok := s.provider.(judgeAnnotator); ok {
		annotator.annotateJudge(&judge)
	}
	return judge
}

// CLIVersion is what the provider's CLI reported, empty for an API provider.
func (s *LLMStrategy) CLIVersion() string {
	if versioned, ok := s.provider.(cliVersioned); ok {
		return versioned.CLIVersion()
	}
	return ""
}

// Grade gives 0 without a request to a doc the query's filters or category
// gate refuse; the model grades only how well the rest answer the query.
func (s *LLMStrategy) Grade(ctx context.Context, q GradingQuery, doc GradingDoc) (int, error) {
	admitted, err := GateAdmits(q, doc)
	if err != nil {
		return GradeUnjudged, err
	}
	if !admitted {
		return GradeNotRelev, nil
	}
	text, err := s.provider.Complete(ctx, CompletionRequest{
		System:    systemPrompt,
		User:      buildGradingPrompt(q, doc, s.contentRunes),
		MaxTokens: llmMaxOutputTokens,
	})
	if err != nil {
		return GradeUnjudged, err
	}
	grade, err := parseGradeJSON(text, doc.ID.String())
	if err != nil {
		return GradeUnjudged, fmt.Errorf("doc %s: %w", doc.ID, err)
	}
	return grade, nil
}

// CLIVersion is the version of the CLI strategy grades through, empty for a
// judge without one.
func CLIVersion(strategy Strategy) string {
	if versioned, ok := strategy.(cliVersioned); ok {
		return versioned.CLIVersion()
	}
	return ""
}
