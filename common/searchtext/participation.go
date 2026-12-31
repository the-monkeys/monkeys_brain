package searchtext

import (
	"strings"
	"unicode/utf8"
)

func ValidProfileName(name string) bool {
	return len(name) <= 255 && strings.TrimSpace(name) != "" && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

// Participation selects exactly one public feed. Empty fields are not a site-feed fallback.
type Participation struct{ Username, Query, Before string }

func (p Participation) Valid() bool {
	if !ValidDiscussionID(p.Before) {
		return false
	}
	if p.Query == "" {
		return ValidProfileName(p.Username)
	}
	return p.Username == "" && len(p.Query) <= 256 && utf8.ValidString(p.Query) && !strings.ContainsRune(p.Query, 0) && utf8.RuneCountInString(strings.TrimSpace(p.Query)) >= 2
}

// Empty IDs mean first page or no targeted reply.
func ValidDiscussionID(id string) bool {
	if len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
