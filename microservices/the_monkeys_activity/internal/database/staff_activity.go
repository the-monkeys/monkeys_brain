package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/the-monkeys/the_monkeys/common/analytics"
)

type readAgg = map[string]any

type ReadReport struct {
	*ActivityDB
	scope analytics.ReadScope
}

func (db *ActivityDB) ReadReport(scope analytics.ReadScope) ReadReport {
	return ReadReport{db, scope}
}

const staffIndices = ActivityEventIndex + "_*,-" + ActivityEventIndex + "_*-*-*"

// Historical page lookups have no read receipt. Keep their lightweight count
// separate so old shards cannot affect verified audiences or reader rankings.
func (db *ActivityDB) historicalOpens(ctx context.Context, window, contentID string) *int64 {
	// This second query is optional. Leave time to return the verified report
	// even if older indices are cold or the first search used most of the RPC.
	const budget = 1500 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < budget+250*time.Millisecond {
		return nil
	}
	days := map[string]int{"24h": 1, "7d": 7, "30d": 30}[window]
	if days == 0 {
		return nil
	}
	filters := []readAgg{
		{"range": readAgg{"@timestamp": readAgg{"gte": "now-" + window, "lte": "now"}}},
		{"term": readAgg{"action.keyword": analytics.Article.Open}},
	}
	if contentID != "" {
		filters = append(filters, readAgg{"term": readAgg{"resource_id.keyword": contentID}})
	}
	exclude := []readAgg{
		{"prefix": readAgg{"session_id.keyword": analytics.Article.Prefix}},
		{"term": readAgg{"client_info.is_bot": true}},
	}
	query := readAgg{
		"size": 0, "track_total_hits": false, "timeout": "1s",
		"query": readAgg{"bool": readAgg{"filter": filters, "must_not": exclude}},
		"aggs":  readAgg{"historical": readAgg{"filter": readAgg{"match_all": readAgg{}}}},
	}
	var result struct {
		Historical struct {
			Count *int64 `json:"doc_count"`
		}
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if err := db.readAggregations(ctx, activityMonths(time.Now(), days), query, &result); err != nil {
		return nil
	}
	return result.Historical.Count
}

// Both reports use identical receipt, article and time boundaries, without hits.
func (db ReadReport) staffReads(ctx context.Context, window, contentID, accountID string, aggs readAgg, output any) error {
	switch window {
	case "24h", "7d", "30d":
	default:
		return fmt.Errorf("unsupported activity range")
	}
	filters := []readAgg{
		{"range": readAgg{"@timestamp": readAgg{"gte": "now-" + window, "lte": "now"}}},
		{"prefix": readAgg{"session_id.keyword": db.scope.Prefix}},
		{"terms": readAgg{"action.keyword": []string{db.scope.Open, db.scope.Duration}}},
	}
	if contentID != "" {
		filters = append(filters, readAgg{"term": readAgg{"resource_id.keyword": contentID}})
	}
	if accountID != "" {
		filters = append(filters, readAgg{"term": readAgg{"account_id.keyword": accountID}})
	}
	query := readAgg{"size": 0, "track_total_hits": false, "timeout": "4s", "query": readAgg{"bool": readAgg{"filter": filters}}, "aggs": aggs}
	// Exclude legacy daily shards but keep all months for delayed receipt delivery.
	return db.readAggregations(ctx, staffIndices, query, output)
}

func (db *ActivityDB) readAggregations(ctx context.Context, indices string, query readAgg, output any) error {
	res, err := db.performSearch(ctx, indices, query)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	result := struct {
		Timeout      json.RawMessage `json:"timed_out"`
		Shards       json.RawMessage `json:"_shards"`
		Aggregations any
	}{Aggregations: output}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return err
	}
	return validateActivitySearch(result.Timeout, result.Shards)
}

func (db ReadReport) StaffActivity(ctx context.Context, window, contentID string) (map[string]any, error) {
	interval := "1d"
	if window == "24h" {
		interval = "1h"
	}
	type obj = map[string]any
	terms := func(field string) obj {
		return obj{"terms": obj{"field": field + ".keyword", "size": 8, "exclude": ""}}
	}
	filter := func(action string, aggs obj) obj {
		return obj{"filter": obj{"term": obj{"action.keyword": action}}, "aggs": aggs}
	}
	readers := obj{"cardinality": obj{"field": "client_info.visitor_id.keyword"}}
	signed := obj{"bool": obj{"filter": obj{"exists": obj{"field": "account_id.keyword"}}, "must_not": obj{"term": obj{"account_id.keyword": ""}}}}
	details := obj{"browsers": terms("client_info.browser"), "systems": terms("client_info.os"), "devices": terms("client_info.device_type"), "sources": terms("traffic_source")}
	diagnostics := obj{"filter": obj{"terms": obj{"network_scope.keyword": []string{"public", "local", "private", "loopback"}}}, "aggs": details}
	opens := obj{
		"readers": readers, "signed": obj{"filter": signed}, "diagnostics": diagnostics,
		"timeline": obj{"date_histogram": obj{"field": "@timestamp", "fixed_interval": interval, "format": "yyyy-MM-dd HH:mm", "min_doc_count": 0}},
	}
	if contentID == "" {
		opens["articles"] = terms("resource_id")
	} else {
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
	aggs := obj{
		"opens": filter(db.scope.Open, opens),
		"durations": filter(db.scope.Duration, obj{
			"engaged": obj{"filter": obj{"range": obj{"duration_ms": obj{"gte": 10000}}}},
			"average": obj{"avg": obj{"field": "duration_ms"}},
		}),
	}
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
		Browsers, Systems, Devices, Networks, Sources series
	}
	type audience struct {
		count
		Readers     distinct
		Diagnostics diagnosticCounts
	}
	var result struct {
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
	if err := db.staffReads(ctx, window, contentID, "", aggs, &result); err != nil {
		return nil, err
	}
	o, d := result.Opens, result.Durations
	if o == nil || d == nil {
		return nil, fmt.Errorf("missing activity aggregates")
	}
	if contentID != "" && o.Signed.N+o.Guest.N != o.N {
		return nil, fmt.Errorf("incomplete reader audience counts")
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
		return obj{"shared": dc.N, "browsers": rows(dc.Browsers), "systems": rows(dc.Systems), "devices": rows(dc.Devices), "networks": rows(dc.Networks), "sources": rows(dc.Sources)}
	}
	data := summary(o.Diagnostics)
	data["opens"], data["signed"], data["readers"] = o.N, o.Signed.N, o.Readers.Value
	if db.scope == analytics.Article {
		if n := db.historicalOpens(ctx, window, contentID); n != nil {
			data["historical_opens"] = *n
		}
	}
	data["engaged"], data["durations"], data["average_ms"] = d.Engaged.N, d.N, avg
	data[db.scope.Name+"s"], data["timeline"] = rows(o.Articles), rows(o.Timeline)
	if contentID != "" || db.scope == analytics.Discussion {
		data[db.scope.ID()] = contentID
	}
	if contentID != "" {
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
