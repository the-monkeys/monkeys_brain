package database

import (
	"context"
	"fmt"
)

// Account reports never include guest aliases, diagnostic fields or a reading history.
// The top ten are indicative, not an authoritative prize decision across shards.
func (db ReadReport) StaffReaders(ctx context.Context, window, contentID, accountID string) (map[string]any, error) {
	type obj = readAgg
	byAccount := obj{
		"terms": obj{"field": "account_id.keyword", "exclude": "", "size": 10, "shard_size": 80,
			"order": []obj{{"engaged": "desc"}, {"opens": "desc"}, {"_key": "asc"}}},
		"aggs": obj{
			"opens": obj{"filter": obj{"term": obj{"action.keyword": db.scope.Open}}},
			"timed": obj{"filter": obj{"term": obj{"action.keyword": db.scope.Duration}}, "aggs": obj{"ms": obj{"sum": obj{"field": "duration_ms"}}}},
			"engaged": obj{"filter": obj{"bool": obj{"filter": []obj{
				{"term": obj{"action.keyword": db.scope.Duration}}, {"range": obj{"duration_ms": obj{"gte": 10000}}},
			}}}},
		},
	}
	type count struct {
		N int64 `json:"doc_count"`
	}
	var result struct {
		Accounts *struct {
			Buckets []struct {
				Key            string
				Opens, Engaged count
				Timed          struct {
					count
					MS struct{ Value float64 }
				}
			}
		}
	}
	if err := db.staffReads(ctx, window, contentID, accountID, obj{"accounts": byAccount}, &result); err != nil {
		return nil, err
	}
	if result.Accounts == nil {
		return nil, fmt.Errorf("missing reader aggregates")
	}
	rows := make([]any, 0, len(result.Accounts.Buckets))
	for _, b := range result.Accounts.Buckets {
		if b.Key == "" || (accountID != "" && b.Key != accountID) {
			return nil, fmt.Errorf("invalid reader group")
		}
		rows = append(rows, obj{"account_id": b.Key, "opens": b.Opens.N, "timed": b.Timed.N, "engaged": b.Engaged.N, "total_ms": b.Timed.MS.Value})
	}
	return obj{db.scope.ID(): contentID, "account_id": accountID, "readers": rows}, nil
}
