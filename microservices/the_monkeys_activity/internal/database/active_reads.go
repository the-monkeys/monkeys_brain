package database

import (
	"context"
	"fmt"
	"time"

	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Page distinct daily reads, never a truncated top-N per shard. SQL checks
// the current author, audience and user status before assigning any credit.
func (db *ActivityDB) ActiveReads(ctx context.Context, period, review string, now time.Time) (readAgg, error) {
	start, ok := analytics.PeriodStart(period, now)
	if !ok {
		return nil, fmt.Errorf("invalid calendar period")
	}
	type obj = readAgg
	term := func(field string) obj { return obj{"terms": obj{"field": field + ".keyword"}} }
	scope := func(r analytics.ReadScope) obj {
		return obj{"bool": obj{"filter": []obj{
			{"term": obj{"action.keyword": r.Duration}}, {"prefix": obj{"session_id.keyword": r.Prefix}},
		}}}
	}
	filter := obj{"bool": obj{
		"filter": []obj{
			{"range": obj{"@timestamp": obj{"gte": start.UnixMilli(), "lt": now.UnixMilli()}}},
			{"range": obj{"duration_ms": obj{"gte": 10000, "lte": 1800000}}},
		},
		"must_not": []obj{{"term": obj{"account_id.keyword": ""}}, {"term": obj{"resource_id.keyword": ""}}},
		"should":   []obj{scope(analytics.Article), scope(analytics.Discussion)}, "minimum_should_match": 1,
	}}
	const size = 1000
	composite := obj{"size": size, "sources": []obj{
		{"account_id": term("account_id")}, {"kind": term("action")}, {"item": term("resource_id")},
		{"day": obj{"date_histogram": obj{"field": "@timestamp", "calendar_interval": "1d", "time_zone": "+05:30", "format": "yyyy-MM-dd"}}},
	}}
	// Compare only the first qualifying action, even for non-selected members.
	metrics := obj{"first": obj{"min": obj{"field": "@timestamp"}}}
	distinct := obj{"composite": composite, "aggs": metrics}
	if review != "" {
		metrics["longest"] = obj{"max": obj{"field": "duration_ms"}}
	}
	items := make([]any, 0)
	for {
		var result struct {
			Distinct *struct {
				After   obj `json:"after_key"`
				Buckets []struct {
					Key            obj
					Count          int `json:"doc_count"`
					First, Longest struct{ Value float64 }
				}
			}
		}
		q := obj{"size": 0, "track_total_hits": false, "timeout": "4s", "query": filter, "aggs": obj{"distinct": distinct}}
		if err := db.readAggregations(ctx, staffIndices, q, &result); err != nil {
			return nil, err
		}
		if result.Distinct == nil || result.Distinct.Buckets == nil {
			return nil, fmt.Errorf("missing daily reads")
		}
		for _, b := range result.Distinct.Buckets {
			if len(items) >= analytics.MaxActiveReads {
				return nil, fmt.Errorf("activity review limit exceeded")
			}
			b.Key["first_ms"] = b.First.Value
			if review != "" && b.Key["account_id"] == review {
				b.Key["longest_ms"] = b.Longest.Value
				b.Key["occurrences"] = b.Count
			}
			items = append(items, b.Key)
		}
		if len(result.Distinct.Buckets) < size {
			break
		}
		if len(result.Distinct.After) == 0 {
			return nil, fmt.Errorf("incomplete daily reads")
		}
		composite["after"] = result.Distinct.After
	}
	return obj{"period": period, "as_of_ms": now.UnixMilli(), "reads": items}, nil
}
