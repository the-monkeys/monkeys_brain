package database

import (
	"context"
	"encoding/json"
	"fmt"
)

// Only read bounded aggregates of receipt-backed events. Never return hits or
// group by a visitor, session, IP address or account.
func (db *ActivityDB) StaffActivity(ctx context.Context, window string) (map[string]any, error) {
	interval := "1d"
	switch window {
	case "24h":
		interval = "1h"
	case "7d", "30d":
	default:
		return nil, fmt.Errorf("unsupported activity range")
	}
	type obj = map[string]any
	terms := func(field string) obj {
		return obj{"terms": obj{"field": field + ".keyword", "size": 8, "exclude": ""}}
	}
	filter := func(action string, aggs obj) obj {
		return obj{"filter": obj{"term": obj{"action.keyword": action}}, "aggs": aggs}
	}
	query := obj{
		"size": 0, "track_total_hits": false, "timeout": "4s",
		"query": obj{"bool": obj{"filter": []obj{
			{"range": obj{"@timestamp": obj{"gte": "now-" + window, "lte": "now"}}},
			{"prefix": obj{"session_id.keyword": "r1-"}},
			{"terms": obj{"action.keyword": []string{"read_blog", "read_duration"}}},
		}}},
		"aggs": obj{
			"opens": filter("read_blog", obj{
				"readers":  obj{"cardinality": obj{"field": "client_info.visitor_id.keyword"}},
				"signed":   obj{"filter": obj{"bool": obj{"filter": obj{"exists": obj{"field": "account_id.keyword"}}, "must_not": obj{"term": obj{"account_id.keyword": ""}}}}},
				"articles": terms("resource_id"),
				"timeline": obj{"date_histogram": obj{"field": "@timestamp", "fixed_interval": interval, "format": "yyyy-MM-dd HH:mm", "min_doc_count": 0}},
				"diagnostics": obj{"filter": obj{"terms": obj{"network_scope.keyword": []string{"public", "local", "private", "loopback"}}}, "aggs": obj{
					"browsers": terms("client_info.browser"), "systems": terms("client_info.os"), "devices": terms("client_info.device_type"),
				}},
			}),
			"durations": filter("read_duration", obj{
				"engaged": obj{"filter": obj{"range": obj{"duration_ms": obj{"gte": 10000}}}},
				"average": obj{"avg": obj{"field": "duration_ms"}},
			}),
		},
	}
	res, err := db.performSearch(ctx, ActivityEventIndex+"_*", query)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	type count struct {
		N int64 `json:"doc_count"`
	}
	type series struct {
		Buckets []struct {
			count
			Key  any    `json:"key"`
			Date string `json:"key_as_string"`
		}
	}
	var result struct {
		Timeout      json.RawMessage `json:"timed_out"`
		Shards       json.RawMessage `json:"_shards"`
		Aggregations struct {
			Opens *struct {
				count
				Readers            struct{ Value int64 }
				Signed             count
				Articles, Timeline series
				Diagnostics        struct{ Browsers, Systems, Devices series }
			}
			Durations *struct {
				count
				Engaged count
				Average struct{ Value *float64 }
			}
		}
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, err
	}
	if err := validateActivitySearch(result.Timeout, result.Shards); err != nil {
		return nil, err
	}
	o, d := result.Aggregations.Opens, result.Aggregations.Durations
	if o == nil || d == nil {
		return nil, fmt.Errorf("missing activity aggregates")
	}
	rows := func(s series) []any {
		out := make([]any, 0, len(s.Buckets))
		for _, b := range s.Buckets {
			label, _ := b.Key.(string)
			if b.Date != "" {
				label = b.Date
			}
			if label != "" && label != "DEVICE_TYPE_UNSPECIFIED" {
				out = append(out, obj{"label": label, "n": b.N})
			}
		}
		return out
	}
	var avg any
	if d.Average.Value != nil {
		avg = *d.Average.Value
	}
	return obj{"opens": o.N, "signed": o.Signed.N, "readers": o.Readers.Value, "engaged": d.Engaged.N, "durations": d.N, "average_ms": avg,
		"articles": rows(o.Articles), "timeline": rows(o.Timeline), "browsers": rows(o.Diagnostics.Browsers), "systems": rows(o.Diagnostics.Systems), "devices": rows(o.Diagnostics.Devices)}, nil
}
