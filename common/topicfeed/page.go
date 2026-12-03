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
)

const MetadataKey = "x-monkeys-topic-page"
const Version = "1"
const PageSize = 24
const MaxTags = 4096
const QueryTimeout = 25 * time.Second

type Request struct {
	Tags   []string `json:"tags"`
	Sense  string   `json:"sense,omitempty"`
	Cursor string   `json:"cursor,omitempty"`
	Slug   string   `json:"slug,omitempty"`
}

type Page struct {
	Blogs      []map[string]any `json:"blogs"`
	NextCursor string           `json:"next_cursor,omitempty"`
	Version    string           `json:"topic_page_version"`
	Topic      string           `json:"topic_label,omitempty"`
}

var slug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (r Request) Validate() error {
	if len(r.Tags) == 0 || len(r.Tags) > MaxTags || len(r.Cursor) > 2048 || (r.Slug != "" && (len(r.Slug) > 256 || !slug.MatchString(r.Slug))) || (r.Sense != "" && (len(r.Sense) > 80 || !slug.MatchString(r.Sense))) {
		return fmt.Errorf("invalid topic page")
	}
	for _, tag := range r.Tags {
		if strings.TrimSpace(tag) == "" || len(tag) > 256 || strings.ContainsAny(tag, "\r\n\x00") {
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
	data, _ := json.Marshal([]any{unique, r.Sense, r.Slug})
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
	if cursor.Topic != "" && (len(cursor.Topic) > 256 || Slugify(cursor.Topic) != r.Slug) {
		return nil, fmt.Errorf("invalid continuation topic")
	}
	var published any
	var id string
	if json.Unmarshal(cursor.Sort[0], &published) != nil || json.Unmarshal(cursor.Sort[1], &id) != nil || id == "" || len(id) > 256 {
		return nil, fmt.Errorf("invalid topic sort")
	}
	switch published.(type) {
	case string, float64, nil:
	default:
		return nil, fmt.Errorf("invalid topic date sort")
	}
	return cursor.Sort, nil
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
