package blog

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPublicationReadinessRequiresPublish(t *testing.T) {
	for _, tc := range []struct {
		name   string
		access []string
		status int
		ready  string
	}{
		{"creation pending", []string{"Create"}, http.StatusAccepted, `"ready":false`},
		{"owner", []string{"Create", "Read", "Edit", "Publish"}, http.StatusOK, `"ready":true`},
		{"editor only", []string{"Read", "Edit"}, http.StatusForbidden, "not allowed"},
		{"viewer with base create permission", []string{"Create", "Read"}, http.StatusForbidden, "not allowed"},
		{"no access", nil, http.StatusForbidden, "not allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			r := gin.New()
			r.GET("/ready", func(ctx *gin.Context) { ctx.Set("user_access_level", tc.access); publicationReadiness(ctx) })
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.ready) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("permission readiness must not be cached")
			}
		})
	}
}
