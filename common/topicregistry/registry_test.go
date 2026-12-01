package topicregistry

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func sampleDefinition() Definition {
	return Definition{TopicID: 41, SenseSlug: "distributed-systems", DisplayLabel: "वितरित प्रणालियाँ / Distributed systems", Category: "Computer science", Definition: "Design and operation of computing systems spread across multiple machines.", TaxonomyVersion: "2026-11-30.v1", Active: true}
}

// All invalid requests must fail before touching any database. In particular,
// labels are rune-bounded, and ordinary Unicode/multiword text remains intact.
func TestValidationBeforeDatabase(t *testing.T) {
	good := sampleDefinition()
	cases := []struct {
		name    string
		mutate  func(*Definition)
		version int64
	}{
		{"missing topic", func(d *Definition) { d.TopicID = 0 }, 0},
		{"topic exceeds legacy integer", func(d *Definition) { d.TopicID = 1 << 31 }, 0},
		{"invalid slug", func(d *Definition) { d.SenseSlug = "Two Words" }, 0},
		{"blank label", func(d *Definition) { d.DisplayLabel = " \u2003 " }, 0},
		{"long unicode label", func(d *Definition) { d.DisplayLabel = strings.Repeat("界", 161) }, 0},
		{"invalid UTF8", func(d *Definition) { d.DisplayLabel = string([]byte{0xff}) }, 0},
		{"control label", func(d *Definition) { d.DisplayLabel = "Computer\nscience" }, 0},
		{"blank category", func(d *Definition) { d.Category = "\t" }, 0},
		{"blank definition", func(d *Definition) { d.Definition = " " }, 0},
		{"punctuation only", func(d *Definition) { d.Definition = "..." }, 0},
		{"oversized definition", func(d *Definition) { d.Definition = strings.Repeat("界", 4001) }, 0},
		{"blank taxonomy", func(d *Definition) { d.TaxonomyVersion = "" }, 0},
		{"invalid taxonomy", func(d *Definition) { d.TaxonomyVersion = "release 1" }, 0},
		{"negative version", func(d *Definition) {}, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := good
			tc.mutate(&d)
			if _, err := NewStore(nil).Upsert(context.Background(), d, tc.version); !errors.Is(err, ErrInvalid) {
				t.Fatalf("want ErrInvalid before storage, got %v", err)
			}
		})
	}
	if _, err := NewStore(nil).Upsert(context.Background(), good, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("valid Unicode definition: %v", err)
	}
	for _, id := range []string{"", "not-a-uuid"} {
		if _, err := NewStore(nil).Get(context.Background(), id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid id accepted: %v", err)
		}
	}
	for _, ids := range [][]int64{{0}, {-1}, {1 << 31}, make([]int64, MaxTopicIDs+1)} {
		if _, err := NewStore(nil).ListActive(context.Background(), ids); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid topic list accepted: %v", err)
		}
	}
	senses, err := NewStore(nil).ListActive(context.Background(), nil)
	if err != nil || senses == nil || len(senses) != 0 {
		t.Fatalf("empty list must be a legitimate empty result without storage: %v", err)
	}
}
