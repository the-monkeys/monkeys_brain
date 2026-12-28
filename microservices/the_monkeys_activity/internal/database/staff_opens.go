package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// StaffOpens supplies only the fields needed for a single item's recent
// diagnostics. The Gateway replaces the internal join key before responding.
func (db ReadReport) StaffOpens(ctx context.Context, contentID string, offset int32) (map[string]any, error) {
	const size = 25
	if contentID == "" || offset < 0 || offset > 9975 || offset%size != 0 {
		return nil, fmt.Errorf("invalid opens query")
	}
	query := readAgg{
		"size": size, "from": offset, "track_total_hits": 10000, "timeout": "4s",
		"sort": []readAgg{{"@timestamp": "desc"}, {"session_id.keyword": "asc"}},
		"query": readAgg{"bool": readAgg{"filter": []readAgg{
			{"range": readAgg{"@timestamp": readAgg{"gte": "now-24h", "lte": "now"}}},
			{"term": readAgg{"resource_id.keyword": contentID}},
			{"term": readAgg{"action.keyword": db.scope.Open}},
			{"prefix": readAgg{"session_id.keyword": db.scope.Prefix}},
		}}},
	}
	rows, total, err := db.openRows(ctx, query, "")
	if err != nil {
		return nil, err
	}
	return readAgg{db.scope.ID(): contentID, "rows": rows, "more": int(offset)+size < total && offset < 9975}, nil
}

// ReviewOpens resolves the first scored duration to its own open. Both
// documents must be in the same account, content, read window and scope.
func (db ReadReport) ReviewOpens(ctx context.Context, account, items string) (readAgg, error) {
	ids := strings.Split(items, ",")
	if account == "" || len(account) > 64 || len(ids) > analytics.ActivityLimit {
		return nil, fmt.Errorf("invalid member review")
	}
	for _, id := range ids {
		if id == "" || len(id) > 64 {
			return nil, fmt.Errorf("invalid review item")
		}
	}
	const limit = 500
	q := readAgg{"size": limit, "track_total_hits": limit + 1, "timeout": "2s",
		"query": readAgg{"bool": readAgg{"filter": []readAgg{
			{"range": readAgg{"@timestamp": readAgg{"gte": "now-24h", "lte": "now"}}},
			{"term": readAgg{"account_id.keyword": account}},
			{"terms": readAgg{"resource_id.keyword": ids}},
			{"terms": readAgg{"action.keyword": []string{analytics.Article.Open, analytics.Article.Duration, analytics.Discussion.Open, analytics.Discussion.Duration}}},
		}}}}
	rows, total, err := db.openRows(ctx, q, account)
	if err != nil {
		return nil, err
	}
	if total != len(rows) || total > limit {
		return nil, fmt.Errorf("incomplete member diagnostics")
	}
	return readAgg{"account_id": account, "rows": rows}, nil
}

func (db ReadReport) openRows(ctx context.Context, query readAgg, account string) ([]any, int, error) {
	query["_source"] = []string{"@timestamp", "session_id", "resource_id", "action", "duration_ms", "account_id", "network_prefix", "city", "country", "traffic_source", "client_info.device_type", "client_info.browser", "client_info.browser_version", "client_info.os", "client_info.os_version"}
	res, err := db.performSearch(ctx, staffIndices, query)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	var result struct {
		Timeout json.RawMessage `json:"timed_out"`
		Shards  json.RawMessage `json:"_shards"`
		Hits    *struct {
			Total struct{ Value int }
			Hits  []struct {
				Source struct {
					Item          string `json:"resource_id"`
					Action        string
					Duration      int64  `json:"duration_ms"`
					At            string `json:"@timestamp"`
					Session       string `json:"session_id"`
					Account       string `json:"account_id"`
					Network       string `json:"network_prefix"`
					Source        string `json:"traffic_source"`
					City, Country string
					Client        struct {
						Device         string `json:"device_type"`
						OS, Browser    string
						OSVersion      string `json:"os_version"`
						BrowserVersion string `json:"browser_version"`
					} `json:"client_info"`
				} `json:"_source"`
			}
		}
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, 0, err
	}
	if err := validateActivitySearch(result.Timeout, result.Shards); err != nil {
		return nil, 0, err
	}
	if result.Hits == nil {
		return nil, 0, fmt.Errorf("missing opens")
	}
	rows := make([]any, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		v := hit.Source
		c := v.Client
		row := readAgg{"at": v.At, "signed": v.Account != "", "session": v.Session,
			"device": c.Device, "os": strings.TrimSpace(c.OS + " " + c.OSVersion), "browser": strings.TrimSpace(c.Browser + " " + c.BrowserVersion),
			"source": v.Source, "network": v.Network, "city": v.City, "country": v.Country}
		if account != "" {
			if v.Account != account {
				return nil, 0, fmt.Errorf("review account mismatch")
			}
			row["item"], row["action"], row["duration_ms"] = v.Item, v.Action, v.Duration
		}
		rows = append(rows, row)
	}
	return rows, result.Hits.Total.Value, nil
}
