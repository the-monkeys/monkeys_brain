package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
		"sort":    []readAgg{{"@timestamp": "desc"}, {"session_id.keyword": "asc"}},
		"_source": []string{"@timestamp", "session_id", "account_id", "network_prefix", "city", "country", "traffic_source", "client_info.device_type", "client_info.browser", "client_info.browser_version", "client_info.os", "client_info.os_version"},
		"query": readAgg{"bool": readAgg{"filter": []readAgg{
			{"range": readAgg{"@timestamp": readAgg{"gte": "now-24h", "lte": "now"}}},
			{"term": readAgg{"resource_id.keyword": contentID}},
			{"term": readAgg{"action.keyword": db.scope.Open}},
			{"prefix": readAgg{"session_id.keyword": db.scope.Prefix}},
		}}},
	}
	res, err := db.performSearch(ctx, staffIndices, query)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var result struct {
		Timeout json.RawMessage `json:"timed_out"`
		Shards  json.RawMessage `json:"_shards"`
		Hits    *struct {
			Total struct{ Value int }
			Hits  []struct {
				Source struct {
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
		return nil, err
	}
	if err := validateActivitySearch(result.Timeout, result.Shards); err != nil {
		return nil, err
	}
	if result.Hits == nil {
		return nil, fmt.Errorf("missing opens")
	}
	rows := make([]any, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		v := hit.Source
		c := v.Client
		rows = append(rows, readAgg{"at": v.At, "signed": v.Account != "", "session": v.Session,
			"device": c.Device, "os": strings.TrimSpace(c.OS + " " + c.OSVersion), "browser": strings.TrimSpace(c.Browser + " " + c.BrowserVersion),
			"source": v.Source, "network": v.Network, "city": v.City, "country": v.Country})
	}
	return readAgg{db.scope.ID(): contentID, "rows": rows, "more": int(offset)+size < result.Hits.Total.Value && offset < 9975}, nil
}
