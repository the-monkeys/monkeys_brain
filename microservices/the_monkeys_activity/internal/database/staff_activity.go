package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Only read bounded aggregates of receipt-backed events. Never return hits or
// group by a visitor, session, IP address or account.
func (db *ActivityDB) StaffActivity(ctx context.Context, window, articleID string) (map[string]any, error) {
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
	filters := []obj{
		{"range": obj{"@timestamp": obj{"gte": "now-" + window, "lte": "now"}}},
		{"prefix": obj{"session_id.keyword": "r1-"}},
		{"terms": obj{"action.keyword": []string{"read_blog", "read_duration"}}},
	}
	readers := obj{"cardinality": obj{"field": "client_info.visitor_id.keyword"}}
	signed := obj{"bool": obj{"filter": obj{"exists": obj{"field": "account_id.keyword"}}, "must_not": obj{"term": obj{"account_id.keyword": ""}}}}
	details := obj{"browsers": terms("client_info.browser"), "systems": terms("client_info.os"), "devices": terms("client_info.device_type")}
	diagnostics := obj{"filter": obj{"terms": obj{"network_scope.keyword": []string{"public", "local", "private", "loopback"}}}, "aggs": details}
	opens := obj{
		"readers": readers, "signed": obj{"filter": signed}, "diagnostics": diagnostics,
		"timeline": obj{"date_histogram": obj{"field": "@timestamp", "fixed_interval": interval, "format": "yyyy-MM-dd HH:mm", "min_doc_count": 0}},
	}
	if articleID == "" {
		opens["articles"] = terms("resource_id")
	} else {
		filters = append(filters, obj{"term": obj{"resource_id.keyword": articleID}})
		details["networks"] = terms("network_scope")
		for key, field := range map[string]string{"browsers": "browser", "systems": "os"} {
			details[key].(obj)["aggs"] = obj{"versions": terms("client_info." + field + "_version")}
		}
		// Keep geography and masked network groups at article level only.
		audience := obj{"readers": readers, "diagnostics": diagnostics}
		opens["signed"] = obj{"filter": signed, "aggs": audience}
		opens["guest"] = obj{"filter": obj{"bool": obj{"must_not": signed}}, "aggs": audience}
		geo := obj{}
		for key, field := range map[string]string{"countries": "country", "cities": "city", "prefixes": "network_prefix"} {
			geo[key] = obj{"terms": obj{"field": field + ".keyword", "size": 8, "min_doc_count": 3, "exclude": ""},
				"aggs": obj{"readers": obj{"cardinality": obj{"field": "client_info.visitor_id.keyword", "precision_threshold": 100}}}}
		}
		opens["public"] = obj{"filter": obj{"term": obj{"network_scope.keyword": "public"}}, "aggs": geo}
	}
	query := obj{
		"size": 0, "track_total_hits": false, "timeout": "4s",
		"query": obj{"bool": obj{"filter": filters}},
		"aggs": obj{
			"opens": filter("read_blog", opens),
			"durations": filter("read_duration", obj{
				"engaged": obj{"filter": obj{"range": obj{"duration_ms": obj{"gte": 10000}}}},
				"average": obj{"avg": obj{"field": "duration_ms"}},
			}),
		},
	}
	// Receipt-backed reads started with the monthly writer. Exclude legacy
	// YYYY-MM-DD shards but keep every month for delayed receipt delivery.
	indices := ActivityEventIndex + "_*,-" + ActivityEventIndex + "_*-*-*"
	res, err := db.performSearch(ctx, indices, query)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	type count struct {
		N int64 `json:"doc_count"`
	}
	type distinct struct{ Value int64 }
	type series struct {
		Buckets []struct {
			count
			Key      any    `json:"key"`
			Date     string `json:"key_as_string"`
			Readers  distinct
			Versions struct {
				Buckets []struct {
					count
					Key string
				}
			}
		}
	}
	type diagnosticCounts struct {
		count
		Browsers, Systems, Devices, Networks series
	}
	type audience struct {
		count
		Readers     distinct
		Diagnostics diagnosticCounts
	}
	var result struct {
		Timeout      json.RawMessage `json:"timed_out"`
		Shards       json.RawMessage `json:"_shards"`
		Aggregations struct {
			Opens *struct {
				count
				Readers            distinct
				Signed, Guest      audience
				Articles, Timeline series
				Diagnostics        diagnosticCounts
				Public             struct{ Countries, Cities, Prefixes series }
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
	if articleID != "" && o.Signed.N+o.Guest.N != o.N {
		return nil, fmt.Errorf("incomplete article audience counts")
	}
	rows := func(s series) []any {
		out := make([]any, 0, len(s.Buckets))
		for _, b := range s.Buckets {
			label, _ := b.Key.(string)
			if b.Date != "" {
				label = b.Date
			}
			if label != "" && label != "DEVICE_TYPE_UNSPECIFIED" {
				for _, v := range b.Versions.Buckets {
					out = append(out, obj{"label": label + " " + v.Key, "n": v.N})
					b.N -= v.N
				}
				if b.N <= 0 && b.Date == "" {
					continue
				}
				out = append(out, obj{"label": label, "n": b.N})
			}
		}
		return out
	}
	var avg any
	if d.Average.Value != nil {
		avg = *d.Average.Value
	}
	summary := func(dc diagnosticCounts) obj {
		return obj{"shared": dc.N, "browsers": rows(dc.Browsers), "systems": rows(dc.Systems), "devices": rows(dc.Devices), "networks": rows(dc.Networks)}
	}
	data := summary(o.Diagnostics)
	data["opens"], data["signed"], data["readers"] = o.N, o.Signed.N, o.Readers.Value
	data["engaged"], data["durations"], data["average_ms"] = d.Engaged.N, d.N, avg
	data["articles"], data["timeline"] = rows(o.Articles), rows(o.Timeline)
	if articleID != "" {
		data["article_id"] = articleID
		data["signed_readers"], data["guest_readers"] = o.Signed.Readers.Value, o.Guest.Readers.Value
		data["signed_diagnostics"], data["guest_diagnostics"] = summary(o.Signed.Diagnostics), summary(o.Guest.Diagnostics)
		p := o.Public
		for key, s := range map[string]series{"countries": p.Countries, "cities": p.Cities, "prefixes": p.Prefixes} {
			for i, b := range s.Buckets {
				label, _ := b.Key.(string)
				if b.Readers.Value < 3 || b.N < 3 || label == "" || strings.EqualFold(label, "unknown") || strings.EqualFold(label, "localhost") {
					s.Buckets[i].Key = nil
				} else if key == "prefixes" {
					// Do not trust a historical mapping to have masked the address.
					scope, masked := analytics.Network(label)
					switch {
					case scope != "public" || masked != label:
						s.Buckets[i].Key = nil
					case strings.Contains(label, ":"):
						s.Buckets[i].Key = masked + "/48"
					default:
						s.Buckets[i].Key = masked + "/24"
					}
				}
			}
			data[key] = rows(s)
		}
	}
	return data, nil
}
