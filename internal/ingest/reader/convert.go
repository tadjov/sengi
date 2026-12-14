package reader

import (
	"fmt"
	"strconv"
	"time"

	"github.com/tadjov/sengi/pkg/apis/mapping"
)

// parseDateTime tries multiple datetime formats to handle inconsistent data
func parseDateTime(value string, primaryFormat string) (time.Time, error) {
	// Try primary format first
	if t, err := time.Parse(primaryFormat, value); err == nil {
		return t, nil
	}

	// Common datetime formats to try as fallbacks
	fallbackFormats := []string{
		"2006-01-02 15:04:05.000000",  // with microseconds
		"2006-01-02 15:04:05",         // without microseconds
		"2006-01-02T15:04:05.000000Z", // ISO with microseconds
		"2006-01-02T15:04:05Z",        // ISO without microseconds
		"2006-01-02T15:04:05",         // ISO local
		time.RFC3339,                  // RFC3339
		time.RFC3339Nano,              // RFC3339 with nanoseconds
	}

	for _, format := range fallbackFormats {
		if format == primaryFormat {
			continue // Skip if already tried
		}
		if t, err := time.Parse(format, value); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("unable to parse datetime value '%s' with any known format", value)
}

// convertValue parses a raw value as fieldType; format is the layout of a date or datetime.
func convertValue(value string, fieldType mapping.Type, format string) (any, error) {
	switch fieldType {
	case mapping.TypeString:
		return value, nil
	case mapping.TypeInteger:
		v, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse integer %q: %w", value, err)
		}
		return v, nil
	case mapping.TypeNumber:
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, fmt.Errorf("parse number %q: %w", value, err)
		}
		return v, nil
	case mapping.TypeBoolean:
		v, err := strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("parse boolean %q: %w", value, err)
		}
		return v, nil
	case mapping.TypeDate:
		t, err := time.Parse(format, value)
		if err != nil {
			return nil, fmt.Errorf("parse date %q: %w", value, err)
		}
		return t, nil
	case mapping.TypeDatetime:
		return parseDateTime(value, format)
	case mapping.TypeURL:
		normalized, ok := NormalizeURL(value)
		if !ok {
			return nil, fmt.Errorf("value %q: %w", value, errInvalidURL)
		}
		return normalized, nil
	default:
		return nil, fmt.Errorf("unsupported type %q", fieldType)
	}
}
