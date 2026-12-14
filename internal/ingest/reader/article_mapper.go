package reader

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/tadjov/sengi/internal/types/document"
	"github.com/tadjov/sengi/internal/types/language"
	"github.com/tadjov/sengi/pkg/apis/mapping"
)

type ArticleMapper struct {
	spec     mapping.Spec
	language language.Code
}

// NewArticleMapper takes a validated spec and the language it resolves to.
func NewArticleMapper(spec mapping.Spec, lang language.Code) *ArticleMapper {
	return &ArticleMapper{spec: spec, language: lang}
}

// Map returns the article without an id, or a *MappingDropError when a required value is missing or invalid.
func (m *ArticleMapper) Map(record map[string]string) (document.Article, error) {
	article := document.Article{Language: m.language}

	for _, field := range m.spec.Fields {
		raw, present := record[field.Source]
		if !present || m.spec.IsMissing(raw) {
			if field.Required {
				return document.Article{}, &MappingDropError{Reason: ReasonMissing, Source: field.Source, Target: field.Target}
			}
			continue
		}

		converted, err := m.convert(raw, field)
		if err == nil && isBlank(converted) {
			err = fmt.Errorf("value %q converted to an empty %s", raw, field.ResolvedType())
		}
		if err == nil {
			err = mapping.Assign(&article, field.Target, converted)
		}
		if err != nil {
			if field.Required {
				return document.Article{}, &MappingDropError{Reason: ReasonInvalid, Source: field.Source, Target: field.Target, Err: err}
			}
			slog.Warn("skipping optional field", "field", field.Target, "error", err)
		}
	}

	article.PublisherDomain = PublisherDomain(article.URL)
	return article, nil
}

var errInvalidURL = errors.New("not an absolute http(s) url")

func (m *ArticleMapper) convert(raw string, field mapping.Field) (any, error) {
	if mapping.IsListTarget(field.Target) {
		return splitList(raw, field.Separator), nil
	}
	return convertValue(raw, field.ResolvedType(), field.ResolvedFormat())
}

// splitList without a separator keeps raw as one element.
func splitList(raw, separator string) []string {
	parts := []string{raw}
	if separator != "" {
		parts = strings.Split(raw, separator)
	}
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			values = append(values, part)
		}
	}
	return values
}

func isBlank(converted any) bool {
	switch v := converted.(type) {
	case string:
		return v == ""
	case time.Time:
		return v.IsZero()
	case []string:
		return len(v) == 0
	default:
		return false
	}
}
