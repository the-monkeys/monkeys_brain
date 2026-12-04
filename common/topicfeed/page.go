package topicfeed

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

// SearchMatcher prepares category membership once, including for sparse scans.
// It accepts only literal tags or meanings already verified by the caller.
func (r Request) SearchMatcher() func([]string, []topicsemantics.PublicSense) bool {
	if r.Search == "" {
		return func([]string, []topicsemantics.PublicSense) bool { return true }
	}
	query := strings.ToLower(strings.TrimSpace(r.Search))
	spelling := func(s string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(s), "-", " ")), " ")
	}
	wanted := make(map[string]bool, len(r.Tags))
	for _, declared := range r.Tags {
		wanted[spelling(declared)] = true
	}
	return func(tags []string, senses []topicsemantics.PublicSense) bool {
		for _, tag := range tags {
			if strings.Contains(strings.ToLower(tag), query) || wanted[spelling(tag)] {
				return true
			}
		}
		for _, sense := range senses {
			if strings.Contains(strings.ToLower(sense.Label), query) || strings.Contains(strings.ToLower(sense.Category), query) {
				return true
			}
		}
		return false
	}
}

const MetadataKey = "x-monkeys-topic-page"
const Version = "2"
const PageSize = 24
const MaxTags = 4096
const QueryTimeout = 25 * time.Second

type Request struct {
	Tags    []string `json:"tags"`
	Sense   string   `json:"sense,omitempty"`
	Cursor  string   `json:"cursor,omitempty"`
	Slug    string   `json:"slug,omitempty"`
	Catalog bool     `json:"catalog,omitempty"`
	Search  string   `json:"search,omitempty"`
	// Registry-derived candidate tags never come from the public request or
	// enter its cursor identity. Final membership uses the current registry.
	SearchCandidates []string `json:"-"`
}

type Page struct {
	Blogs      []map[string]any `json:"blogs"`
	NextCursor string           `json:"next_cursor,omitempty"`
	Version    string           `json:"topic_page_version"`
	Topic      string           `json:"topic_label,omitempty"`
}

var slug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (r Request) Validate() error {
	if (!r.Catalog && (len(r.Tags) == 0 || r.Search != "")) || (r.Catalog && (r.Search == "" && len(r.Tags) != 0 || r.Sense != "" || r.Slug != "")) || len(r.Tags) > MaxTags || len(r.SearchCandidates) > 2000 || len(r.Cursor) > 2048 || (r.Slug != "" && (len(r.Slug) > 256 || !slug.MatchString(r.Slug))) || (r.Sense != "" && (len(r.Sense) > 80 || !slug.MatchString(r.Sense))) {
		return fmt.Errorf("invalid topic page")
	}
	if r.Search != "" {
		if !utf8.ValidString(r.Search) || strings.TrimSpace(r.Search) == "" || utf8.RuneCountInString(r.Search) > 100 {
			return fmt.Errorf("invalid topic search")
		}
		for _, ch := range r.Search {
			if unicode.IsControl(ch) {
				return fmt.Errorf("invalid topic search")
			}
		}
	}
	for _, tag := range r.Tags {
		if strings.TrimSpace(tag) == "" || !utf8.ValidString(tag) || utf8.RuneCountInString(tag) > 256 || strings.ContainsAny(tag, "\r\n\x00") {
			return fmt.Errorf("invalid topic tag")
		}
	}
	_, err := r.After()
	return err
}

func (r Request) scope() string {
	tags := append([]string(nil), r.Tags...)
	sort.Strings(tags)
	unique := tags[:0]
	for _, tag := range tags {
		if len(unique) == 0 || unique[len(unique)-1] != tag {
			unique = append(unique, tag)
		}
	}
	scope := []any{unique, r.Sense, r.Slug}
	if r.Catalog {
		scope = append(scope, true)
	}
	if r.Search != "" {
		scope = append(scope, r.Search)
	}
	data, _ := json.Marshal(scope)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

type continuation struct {
	Scope string            `json:"scope"`
	Sort  []json.RawMessage `json:"sort"`
	Topic string            `json:"topic,omitempty"`
}

func (r Request) After() ([]json.RawMessage, error) {
	if r.Cursor == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(r.Cursor)
	var cursor continuation
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Scope != r.scope() || len(cursor.Sort) != 2 {
		return nil, fmt.Errorf("invalid topic continuation")
	}
	if cursor.Topic != "" && (!utf8.ValidString(cursor.Topic) || utf8.RuneCountInString(cursor.Topic) > 256 || strings.ContainsAny(cursor.Topic, "\r\n\x00") || Slugify(cursor.Topic) != r.Slug) {
		return nil, fmt.Errorf("invalid continuation topic")
	}
	if err := ValidateSort(cursor.Sort); err != nil {
		return nil, err
	}
	return cursor.Sort, nil
}

// ValidateSort checks Elasticsearch's date and stable-ID tuple without building
// a cursor or hashing the request's entire category membership.
func ValidateSort(values []json.RawMessage) error {
	if len(values) != 2 {
		return fmt.Errorf("invalid topic sort")
	}
	var published any
	var id string
	if json.Unmarshal(values[0], &published) != nil || json.Unmarshal(values[1], &id) != nil || id == "" || len(id) > 256 {
		return fmt.Errorf("invalid topic sort")
	}
	switch published.(type) {
	case string, float64, nil:
	default:
		return fmt.Errorf("invalid topic date sort")
	}
	return nil
}

// SameSort compares validated tuples by value, including equivalent JSON number
// spellings. Elasticsearch date sort values use epoch milliseconds.
func SameSort(a, b []json.RawMessage) bool {
	if ValidateSort(a) != nil || ValidateSort(b) != nil {
		return false
	}
	var aID, bID string
	_ = json.Unmarshal(a[1], &aID)
	_ = json.Unmarshal(b[1], &bID)
	if aID != bID {
		return false
	}
	var aDate, bDate any
	_ = json.Unmarshal(a[0], &aDate)
	_ = json.Unmarshal(b[0], &bDate)
	return aDate == bDate
}

func (r Request) CursorTopic() string {
	data, _ := base64.RawURLEncoding.DecodeString(r.Cursor)
	var cursor continuation
	_ = json.Unmarshal(data, &cursor)
	return cursor.Topic
}

func (r Request) Continue(sort []json.RawMessage, topic ...string) (string, error) {
	label := r.CursorTopic()
	if len(topic) > 0 {
		label = topic[0]
	}
	data, err := json.Marshal(continuation{Scope: r.scope(), Sort: sort, Topic: label})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(data)
	next := r
	next.Cursor = encoded
	if err := next.Validate(); err != nil {
		return "", err
	}
	return encoded, nil
}

// Preserve the established topic URL spelling, including legacy unregistered
// tags. This does not make symbol-distinct tag identities interchangeable.
func Slugify(label string) string {
	var out strings.Builder
	space := false
	for _, r := range strings.ToLower(label) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if space && out.Len() > 0 {
				out.WriteByte('-')
			}
			out.WriteRune(r)
			space = false
		} else if r == '-' || unicode.IsSpace(r) {
			space = true
		}
	}
	return out.String()
}
