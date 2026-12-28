package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Reuse the configured read pipeline only when a staff member opens the
// timeline. Simulating a batch of coarse prefixes creates no indexed records.
func (db *ActivityDB) ActionPlaces(ctx context.Context, networks string) (readAgg, error) {
	places := readAgg{}
	pipeline := os.Getenv("ACTIVITY_GEOIP_PIPELINE")
	if pipeline == "" || networks == "" {
		return places, nil
	}
	prefixes := strings.Split(networks, ",")
	if len(prefixes) > 100 {
		return nil, fmt.Errorf("too many networks")
	}
	docs := make([]readAgg, 0, len(prefixes))
	for _, p := range prefixes {
		if scope, network := analytics.Network(p); scope != "public" || p != network {
			return nil, fmt.Errorf("invalid network")
		}
		docs = append(docs, readAgg{"_source": readAgg{"network_prefix": p}})
	}
	body, err := json.Marshal(readAgg{"docs": docs})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/_ingest/pipeline/"+url.PathEscape(pipeline)+"/_simulate", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := db.client.Perform(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var result struct {
		Docs []struct {
			Doc struct {
				Source struct {
					Prefix        string `json:"network_prefix"`
					City, Country string
				} `json:"_source"`
			}
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&result) != nil {
		return nil, fmt.Errorf("location lookup unavailable")
	}
	for _, d := range result.Docs {
		v := d.Doc.Source
		if v.Prefix != "" {
			places[v.Prefix] = readAgg{"city": v.City, "country": v.Country}
		}
	}
	return places, nil
}
