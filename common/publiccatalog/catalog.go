// Package publiccatalog defines bounded anonymous article discovery.
package publiccatalog

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Version = "1"
const MetadataKey = "x-monkeys-public-catalog"
const PageSize = 500
const ManifestSize = 5000
const MaxResponseBytes = 64 << 20
const QueryTimeout = 25 * time.Second

type Request struct {
	Orbiter           bool   `json:"orbiter,omitempty"`
	Partitions        bool   `json:"partitions,omitempty"`
	AfterPartition    string `json:"after_partition,omitempty"`
	Partition         string `json:"partition,omitempty"`
	BlogID            string `json:"blog_id,omitempty"`
	IncludeRestricted bool   `json:"include_restricted,omitempty"`
}
type Manifest struct {
	Version       string   `json:"catalog_version"`
	Partitions    []string `json:"partitions"`
	NextPartition string   `json:"next_partition,omitempty"`
}
type Location struct {
	Path              string `json:"path"`
	PublishedTime     string `json:"published_time"`
	ContentModifiedAt string `json:"content_modified_at,omitempty"`
}
type Page struct {
	Version                 string           `json:"catalog_version"`
	Blogs                   []map[string]any `json:"blogs"`
	RestrictedPostLocations []Location       `json:"restrictedPostLocations,omitempty"`
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

func ValidID(id string) bool { return identifier.MatchString(id) }
func PartitionNumber(value string) (int64, error) {
	if !decimal.MatchString(value) {
		return 0, fmt.Errorf("invalid partition")
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number > (math.MaxInt64-1)/PageSize {
		return 0, fmt.Errorf("invalid partition")
	}
	return number, nil
}
func (r Request) Validate() error {
	modes := 0
	if r.Orbiter {
		modes++
	}
	if r.Partitions {
		modes++
	}
	if r.Partition != "" {
		modes++
	}
	if r.BlogID != "" {
		modes++
	}
	if modes != 1 || r.AfterPartition != "" && !r.Partitions || r.IncludeRestricted && r.Partition == "" {
		return fmt.Errorf("invalid catalog selectors")
	}
	if r.Partition != "" {
		if _, err := PartitionNumber(r.Partition); err != nil {
			return err
		}
	}
	if r.AfterPartition != "" {
		if _, err := PartitionNumber(r.AfterPartition); err != nil {
			return err
		}
	}
	if r.BlogID != "" && !ValidID(r.BlogID) {
		return fmt.Errorf("invalid article ID")
	}
	return nil
}
func ParseQuery(values url.Values) (Request, error) {
	var r Request
	for key, items := range values {
		if len(items) != 1 || items[0] == "" {
			return r, fmt.Errorf("invalid catalog query")
		}
		switch key {
		case "orbiter":
			if items[0] != "1" {
				return r, fmt.Errorf("invalid Orbiter selector")
			}
			r.Orbiter = true
		case "partitions":
			if items[0] != "1" {
				return r, fmt.Errorf("invalid partitions selector")
			}
			r.Partitions = true
		case "after_partition":
			r.AfterPartition = items[0]
		case "partition":
			r.Partition = items[0]
		case "blog_id":
			r.BlogID = items[0]
		case "include_restricted":
			if items[0] != "1" {
				return r, fmt.Errorf("invalid restricted selector")
			}
			r.IncludeRestricted = true
		default:
			return r, fmt.Errorf("unsupported catalog selector")
		}
	}
	return r, r.Validate()
}

// Bounds returns an exclusive lower and inclusive upper SQL primary-key bound.
func (r Request) Bounds() (int64, int64, error) {
	if err := r.Validate(); err != nil || r.Partition == "" {
		return 0, 0, fmt.Errorf("invalid partition request")
	}
	number, _ := PartitionNumber(r.Partition)
	lower := number * PageSize
	upper := int64(math.MaxInt64)
	if lower <= math.MaxInt64-PageSize {
		upper = lower + PageSize
	}
	return lower, upper, nil
}

// EligibleSource rejects source-side publication restrictions independently of
// the live SQL/moderation decision. Missing legacy fields retain their defaults.
// NSFW is deliberately left to anonymous policy and capability-only projection.
func EligibleSource(row map[string]any) bool {
	if row == nil {
		return false
	}
	for _, field := range []string{"is_private", "is_draft", "is_archived", "is_scheduled", "is_deleted", "content_unavailable", "unavailable", "moderation_unavailable"} {
		if raw, ok := row[field]; ok {
			value, valid := raw.(bool)
			if !valid || value {
				return false
			}
		}
	}
	if raw, ok := row["is_public"]; ok {
		value, valid := raw.(bool)
		if !valid || !value {
			return false
		}
	}
	for _, field := range []string{"audience", "Audience", "visibility", "group_visibility"} {
		if raw, ok := row[field]; ok {
			value, valid := raw.(string)
			if !valid || strings.TrimSpace(value) != "" && value != "public" {
				return false
			}
		}
	}
	if raw, ok := row["status"]; ok {
		value, valid := raw.(string)
		if !valid || !strings.EqualFold(value, "published") {
			return false
		}
	}
	if raw, ok := row["deleted_at"]; ok && raw != nil && raw != "" {
		return false
	}
	if raw, ok := row["published_time"]; ok {
		value, valid := raw.(string)
		if !valid {
			return false
		}
		if value != "" {
			at, err := time.Parse(time.RFC3339Nano, value)
			if err != nil || at.After(time.Now()) {
				return false
			}
		}
	}
	return true
}
