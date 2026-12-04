package services

import (
	"context"
	"strings"

	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

type publicSenseRegistry interface {
	PublicSenses(context.Context, []string) ([]topicsemantics.PublicSense, error)
}

// Share the enrichment worker's existing pool; serving never provisions a model.
func (blog *BlogService) SetTopicRegistry(registry publicSenseRegistry) {
	blog.topicRegistry = registry
}

func canonicalSenseKey(s topicsemantics.PublicSense) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(s.TopicLabel), "-", " ")), " ") + "\x00" + s.Slug
}

// Resolve identity from the registry, not whichever articles happen to be on a
// page. Old assignments cannot redefine a URL after a definition changes.
func canonicalTopicSenses(page *topicfeed.Page, active []topicsemantics.PublicSense, request topicfeed.Request) {
	wanted := map[string]bool{}
	for _, tag := range request.Tags {
		wanted[canonicalSenseKey(topicsemantics.PublicSense{TopicLabel: tag, Slug: request.Sense})] = true
	}
	canonical := map[string]topicsemantics.PublicSense{}
	ambiguous := map[string]bool{}
	for _, sense := range active {
		key := canonicalSenseKey(sense)
		if previous, ok := canonical[key]; ok && (previous.ID != sense.ID || previous.TopicID != sense.TopicID || previous.Label != sense.Label || previous.Category != sense.Category) {
			ambiguous[key] = true
		}
		canonical[key] = sense
	}
	rows := page.Blogs[:0]
	matchesSearch := request.SearchMatcher()
	for _, row := range page.Blogs {
		assignments, _ := row["topic_senses"].([]topicsemantics.PublicSense)
		kept := []topicsemantics.PublicSense{}
		matched := request.Sense == ""
		for _, sense := range assignments {
			key := canonicalSenseKey(sense)
			current, ok := canonical[key]
			if !ok || ambiguous[key] || current.ID != sense.ID || current.TopicID != sense.TopicID || current.Label != sense.Label || current.Category != sense.Category {
				continue
			}
			kept = append(kept, sense)
			matched = matched || sense.Slug == request.Sense && wanted[key]
		}
		delete(row, "topic_senses")
		if len(kept) > 0 {
			row["topic_senses"] = kept
		}
		tags := []string{}
		switch value := row["tags"].(type) {
		case []string:
			tags = value
		case []any:
			for _, item := range value {
				if tag, ok := item.(string); ok {
					tags = append(tags, tag)
				}
			}
		}
		if matched && matchesSearch(tags, kept) {
			rows = append(rows, row)
		}
	}
	page.Blogs = rows
}
