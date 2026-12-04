package services

import (
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"testing"
)

func TestTopicPagesUseOneRegistryIdentityAcrossPageBoundaries(t *testing.T) {
	current := topicsemantics.PublicSense{ID: "current", TopicID: 7, TopicLabel: "Model", Slug: "ai-model", Label: "AI model", Category: "Technology"}
	stale := current
	stale.Label = "Previous definition"
	other := current
	other.ID, other.TopicID, other.TopicLabel = "other", 8, "model"
	row := func(s topicsemantics.PublicSense) map[string]any {
		return map[string]any{"topic_senses": []topicsemantics.PublicSense{s}}
	}
	for _, assignment := range []topicsemantics.PublicSense{current, stale, other} {
		page := topicfeed.Page{Blogs: []map[string]any{row(assignment)}}
		canonicalTopicSenses(&page, []topicsemantics.PublicSense{current}, topicfeed.Request{Tags: []string{"Model"}, Sense: "ai-model"})
		want := 0
		if assignment == current {
			want = 1
		}
		if len(page.Blogs) != want {
			t.Fatalf("page accepted stale or alternate identity: %+v", page)
		}
	}
	page := topicfeed.Page{Blogs: []map[string]any{row(current)}}
	canonicalTopicSenses(&page, []topicsemantics.PublicSense{current, other}, topicfeed.Request{Tags: []string{"Model"}, Sense: "ai-model"})
	if len(page.Blogs) != 0 {
		t.Fatal("registry ambiguity must suppress the qualified URL before the conflicting article page")
	}
}

func TestUnavailableRegistryPreservesLiteralArticlesWithoutMeaningClaims(t *testing.T) {
	page := topicfeed.Page{Blogs: []map[string]any{{"blog_id": "authored", "topic_senses": []topicsemantics.PublicSense{{ID: "stale"}}}}}
	canonicalTopicSenses(&page, nil, topicfeed.Request{Tags: []string{"Model"}})
	if len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "authored" || page.Blogs[0]["topic_senses"] != nil {
		t.Fatal("literal content or registry meaning changed")
	}
}

func TestQualifiedTopicDoesNotBorrowAnotherTagsSameSlug(t *testing.T) {
	other := topicsemantics.PublicSense{ID: "b", TopicID: 8, TopicLabel: "Other", Slug: "shared", Label: "Other meaning", Category: "Technology"}
	page := topicfeed.Page{Blogs: []map[string]any{{"blog_id": "multi-tag", "topic_senses": []topicsemantics.PublicSense{other}}}}
	canonicalTopicSenses(&page, []topicsemantics.PublicSense{other}, topicfeed.Request{Tags: []string{"Model"}, Sense: "shared"})
	if len(page.Blogs) != 0 {
		t.Fatal("another tag's meaning widened qualified topic membership")
	}
}

func TestGlobalSearchCannotMatchStaleOrConflictingMeanings(t *testing.T) {
	current := topicsemantics.PublicSense{ID: "current", TopicID: 7, TopicLabel: "Model", Slug: "ai-model", Label: "AI models", Category: "Technology"}
	stale := current
	stale.Category = "Fashion"
	for _, assignment := range []topicsemantics.PublicSense{current, stale} {
		page := topicfeed.Page{Blogs: []map[string]any{{"tags": []string{"Model"}, "topic_senses": []topicsemantics.PublicSense{assignment}}}}
		canonicalTopicSenses(&page, []topicsemantics.PublicSense{current}, topicfeed.Request{Catalog: true, Search: "fashion"})
		if len(page.Blogs) != 0 {
			t.Fatal("search borrowed an outdated meaning")
		}
	}
	page := topicfeed.Page{Blogs: []map[string]any{{"tags": []string{"Model"}, "topic_senses": []topicsemantics.PublicSense{current}}}}
	canonicalTopicSenses(&page, []topicsemantics.PublicSense{current}, topicfeed.Request{Catalog: true, Search: "technology"})
	if len(page.Blogs) != 1 {
		t.Fatal("current semantic category disappeared from global search")
	}
}
