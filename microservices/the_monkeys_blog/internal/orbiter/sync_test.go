package orbiter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPullUsesPrivateAPIAndOpaqueCursor(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "ApiKey demo" || r.URL.Path != "/v1/changes" || r.URL.Query().Get("cursor") != "a+/=" || r.URL.Query().Get("limit") != "100" {
			t.Error("invalid changes request")
		}
		w.Write([]byte(`{"items":[],"next_cursor":"new"}`))
	}))
	defer api.Close()
	c, err := newClient(api.URL, "demo")
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.page(context.Background(), "changes", "a+/=")
	if err != nil || len(page.Items) != 0 || page.Next != "new" {
		t.Fatalf("empty page should preserve cursor: %v", err)
	}
}
