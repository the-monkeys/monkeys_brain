package topicregistry

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	senseSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	taxonomyPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func normalizeDefinition(d Definition, expectedVersion int64) (Definition, error) {
	if d.TopicID <= 0 || d.TopicID > math.MaxInt32 || expectedVersion < 0 {
		return Definition{}, fmt.Errorf("%w: invalid legacy topic ID or expected version", ErrInvalid)
	}
	if len(d.SenseSlug) < 1 || len(d.SenseSlug) > 80 || !senseSlugPattern.MatchString(d.SenseSlug) {
		return Definition{}, fmt.Errorf("%w: sense_slug must be 1..80 lowercase ASCII letters/digits separated by hyphens", ErrInvalid)
	}
	if len(d.TaxonomyVersion) < 1 || len(d.TaxonomyVersion) > 64 || !taxonomyPattern.MatchString(d.TaxonomyVersion) {
		return Definition{}, fmt.Errorf("%w: taxonomy_version must be a 1..64 character release token", ErrInvalid)
	}
	fields := []struct {
		name      string
		value     *string
		maximum   int
		multiline bool
	}{
		{"display_label", &d.DisplayLabel, 160, false},
		{"category", &d.Category, 100, false},
		{"definition", &d.Definition, 4000, true},
	}
	for _, field := range fields {
		text := *field.value
		if !utf8.ValidString(text) {
			return Definition{}, fmt.Errorf("%w: %s must be valid UTF-8", ErrInvalid, field.name)
		}
		text = strings.TrimSpace(text)
		if field.name == "definition" && len(text) > 4096 {
			return Definition{}, fmt.Errorf("%w: definition exceeds the embedding byte limit", ErrInvalid)
		}
		meaningful := false
		if n := utf8.RuneCountInString(text); n < 1 || n > field.maximum {
			return Definition{}, fmt.Errorf("%w: %s must contain 1..%d Unicode characters", ErrInvalid, field.name, field.maximum)
		}
		for _, r := range text {
			if unicode.IsControl(r) && !(field.multiline && (r == '\n' || r == '\t')) {
				return Definition{}, fmt.Errorf("%w: %s contains a control character", ErrInvalid, field.name)
			}
			meaningful = meaningful || unicode.IsLetter(r) || unicode.IsNumber(r)
		}
		if !meaningful {
			return Definition{}, fmt.Errorf("%w: %s needs meaningful text", ErrInvalid, field.name)
		}
		*field.value = text
	}
	return d, nil
}
