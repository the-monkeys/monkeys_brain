package topicenrichment

import (
	"context"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

// SearchTopicLabels supplies bounded candidate tags for label/category search.
// SQL definitions alone never expose a link: an eligible article and the full
// canonical identity check must still agree before it reaches the directory.
func (r *SQLRegistry) SearchTopicLabels(ctx context.Context, query string) ([]string, error) {
	if r == nil || r.db == nil || (topicfeed.Request{Catalog: true, Search: query}).Validate() != nil {
		return nil, topicregistry.ErrUnavailable
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(call, `SELECT DISTINCT t.description FROM topics t JOIN topic_senses s ON s.topic_id=t.id WHERE s.active AND (strpos(lower(s.display_label),lower($1))>0 OR strpos(lower(s.category),lower($1))>0) ORDER BY t.description LIMIT 2001`, strings.TrimSpace(query))
	if err != nil {
		return nil, topicregistry.ErrUnavailable
	}
	defer rows.Close()
	labels := []string{}
	for rows.Next() {
		var label string
		if rows.Scan(&label) != nil {
			return nil, topicregistry.ErrUnavailable
		}
		labels = append(labels, label)
		if len(labels) > topicregistry.MaxListSenses {
			return nil, topicregistry.ErrLimit
		}
	}
	if rows.Err() != nil {
		return nil, topicregistry.ErrUnavailable
	}
	return labels, nil
}

// PublicSenses resolves every spelling-equivalent registry identity before
// article pagination. Unlike classification, it cannot prefer one exact alias
// and overlook a conflicting identity on a later article page.
func (r *SQLRegistry) PublicSenses(ctx context.Context, tags []string) ([]topicsemantics.PublicSense, error) {
	if len(tags) == 0 {
		return []topicsemantics.PublicSense{}, nil
	}
	if r == nil || r.db == nil || len(tags) > topicfeed.MaxTags {
		return nil, topicregistry.ErrUnavailable
	}
	keys := []string{}
	seen := map[string]bool{}
	for _, tag := range tags {
		key := strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(tag), "-", " ")), " ")
		if key == "" {
			return nil, ErrSourceInput
		}
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	// Go's Unicode White_Space set, plus the hyphen alias accepted by topic pages.
	spaces := "-\t\n\v\f\r\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(call, `SELECT s.id::text,s.topic_id,s.sense_slug,s.display_label,s.category,t.description FROM topics t JOIN topic_senses s ON s.topic_id=t.id WHERE s.active AND btrim(regexp_replace(translate(lower(t.description),$2,repeat(' ',char_length($2))),' +',' ','g'))=ANY($1) ORDER BY s.topic_id,s.sense_slug LIMIT 2001`, pq.Array(keys), spaces)
	if err != nil {
		return nil, topicregistry.ErrUnavailable
	}
	defer rows.Close()
	result := []topicsemantics.PublicSense{}
	for rows.Next() {
		var sense topicsemantics.PublicSense
		if rows.Scan(&sense.ID, &sense.TopicID, &sense.Slug, &sense.Label, &sense.Category, &sense.TopicLabel) != nil {
			return nil, topicregistry.ErrUnavailable
		}
		result = append(result, sense)
		if len(result) > topicregistry.MaxListSenses {
			return nil, topicregistry.ErrLimit
		}
	}
	if rows.Err() != nil {
		return nil, topicregistry.ErrUnavailable
	}
	return result, nil
}
