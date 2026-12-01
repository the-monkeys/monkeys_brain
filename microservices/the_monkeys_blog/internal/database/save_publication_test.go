package database

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestLateDraftSaveCannotReplacePublishedOrArchivedArticle(t *testing.T) {
	for _, state := range []string{`"is_draft":false`, `"is_draft":"false"`, `"is_draft":true,"is_archived":true`} {
		t.Run(state, func(t *testing.T) {
			writes := 0
			es := scopeStorage(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return scopeResponse(http.StatusOK, fmt.Sprintf(`{"_source":{%s},"_seq_no":4,"_primary_term":2}`, state)), nil
				}
				writes++
				return scopeResponse(http.StatusOK, `{"result":"updated"}`), nil
			})
			res, err := es.SaveBlog(context.Background(), map[string]interface{}{"blog_id": "draft1", "is_draft": true, "blog": map[string]interface{}{"blocks": []interface{}{}}})
			if res != nil {
				res.Body.Close()
			}
			if err == nil || writes != 0 {
				t.Fatalf("late save must fail without replacing article: writes=%d err=%v", writes, err)
			}
		})
	}
}

func TestDraftEditRetainsAuthoritativeSchedule(t *testing.T) {
	var written map[string]interface{}
	es := scopeStorage(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return scopeResponse(http.StatusOK, `{"_source":{"is_draft":true,"is_scheduled":true,"schedule_time":"2026-12-15T10:00:00Z","timezone":"Asia/Calcutta"},"_seq_no":4,"_primary_term":2}`), nil
		}
		if req.URL.Query().Get("if_seq_no") != "4" || req.URL.Query().Get("if_primary_term") != "2" {
			t.Fatal("schedule retention must use conditional indexing")
		}
		if err := json.NewDecoder(req.Body).Decode(&written); err != nil {
			t.Fatal(err)
		}
		return scopeResponse(http.StatusOK, `{"result":"updated"}`), nil
	})
	res, err := es.SaveBlog(context.Background(), map[string]interface{}{"blog_id": "draft1", "is_draft": true, "is_scheduled": false, "schedule_time": "changed", "timezone": "changed"})
	if res != nil {
		res.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	if written["is_scheduled"] != true || written["schedule_time"] != "2026-12-15T10:00:00Z" || written["timezone"] != "Asia/Calcutta" {
		t.Fatalf("autosave changed the schedule: %+v", written)
	}
}
