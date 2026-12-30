package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v8/esapi"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// The dashboard can match a supplied content ID without listing private slugs.
func referralKey(section, item string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(section+"/"+item)))
}

func (db *ActivityDB) SaveReferral(ctx context.Context, req *pb.TrackActivityRequest) error {
	section, item, source := req.Resource, req.ResourceId, req.GetClientInfo().GetUtmSource()
	if !analytics.ValidReferral(section, item, source, req.SessionId) {
		return fmt.Errorf("invalid referral")
	}
	now := time.Now().UTC()
	doc := readAgg{"@timestamp": now, "action": analytics.ReferralAction, "referral_section": section,
		"traffic_source": source, "referral_signed": req.GetMetadata().GetFields()["signed"].GetBoolValue()}
	if item != "" {
		doc["referral_item"] = referralKey(section, item)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	res, err := (esapi.IndexRequest{Index: ActivityEventIndex + "_" + now.Format("2006-01"), DocumentID: "ref_" + req.SessionId, OpType: "create", Body: bytes.NewReader(data)}).Do(ctx, db.client)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() && res.StatusCode != http.StatusConflict {
		return fmt.Errorf("index referral: %d", res.StatusCode)
	}
	return nil
}

// Match the monthly writer and legacy daily indices in the requested UTC months.
func activityMonths(now time.Time, days int) string {
	start := now.UTC().AddDate(0, 0, -days)
	month := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	var indices []string
	for !month.After(now) {
		indices = append(indices, ActivityEventIndex+"_"+month.Format("2006-01")+"*")
		month = month.AddDate(0, 1, 0)
	}
	return strings.Join(indices, ",")
}

func referralIndices(now time.Time, days int) string {
	return activityMonths(now, days) + ",-" + ActivityEventIndex + "_*-*-*"
}

func (db *ActivityDB) ReferralReport(ctx context.Context, window, section, item string) (map[string]any, error) {
	days := map[string]int{"24h": 1, "7d": 7, "30d": 30}[window]
	if days == 0 || (section != "" || item != "") && !analytics.ReferralTarget(section, item) {
		return nil, fmt.Errorf("invalid referral filter")
	}
	filters := []readAgg{
		{"term": readAgg{"action.keyword": analytics.ReferralAction}},
		{"range": readAgg{"@timestamp": readAgg{"gte": "now-" + window, "lte": "now"}}},
	}
	if section != "" {
		filters = append(filters, readAgg{"term": readAgg{"referral_section.keyword": section}})
	}
	if item != "" {
		filters = append(filters, readAgg{"term": readAgg{"referral_item.keyword": referralKey(section, item)}})
	}
	dimension := func(field string) readAgg {
		return readAgg{"terms": readAgg{"field": field + ".keyword", "size": 64},
			"aggs": readAgg{"signed": readAgg{"filter": readAgg{"term": readAgg{"referral_signed": true}}}}}
	}
	query := readAgg{"size": 0, "track_total_hits": false, "timeout": "4s", "query": readAgg{"bool": readAgg{"filter": filters}},
		"aggs": readAgg{"sources": dimension("traffic_source"), "sections": dimension("referral_section")}}
	type count struct {
		N int64 `json:"doc_count"`
	}
	type grouping struct {
		Buckets []struct {
			Key string
			count
			Signed count
		}
		Other int64 `json:"sum_other_doc_count"`
	}
	var result struct{ Sources, Sections grouping }
	if err := db.readAggregations(ctx, referralIndices(time.Now(), days), query, &result); err != nil {
		return nil, err
	}
	report := readAgg{"section": section, "range": window}
	for name, group := range map[string]grouping{"sources": result.Sources, "sections": result.Sections} {
		if group.Buckets == nil || group.Other != 0 {
			return nil, fmt.Errorf("incomplete referral results")
		}
		rows := make([]any, 0, len(group.Buckets))
		for _, b := range group.Buckets {
			rows = append(rows, readAgg{"label": b.Key, "n": b.N, "signed": b.Signed.N})
		}
		report[name] = rows
	}
	return report, nil
}
