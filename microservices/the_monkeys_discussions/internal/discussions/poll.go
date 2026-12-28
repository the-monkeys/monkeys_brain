package discussions

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

func ValidatePoll(body string, options []string) ([]string, error) {
	if strings.TrimSpace(body) == "" || len(options) < 2 || len(options) > 6 {
		return nil, errors.New("Add a question and 2 to 6 options.")
	}
	clean := make([]string, 0, len(options))
	for _, raw := range options {
		label := strings.Join(strings.Fields(raw), " ")
		if label == "" || strings.IndexFunc(label, unicode.IsControl) >= 0 || utf8.RuneCountInString(label) > 100 {
			return nil, errors.New("Use 1 to 100 characters per option.")
		}
		for _, prev := range clean {
			if strings.EqualFold(label, prev) {
				return nil, errors.New("Each option must be different.")
			}
		}
		clean = append(clean, label)
	}
	return clean, nil
}
