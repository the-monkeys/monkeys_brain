package moderation

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTopicPageCannotBypassAnonymousPolicyFilter(t *testing.T) {
	r := gin.New()
	r.Use(New(catalogPolicy{&fakePolicy{}}).Middleware(nil))
	r.POST("/api/v2/blog/topic-feed", func(c *gin.Context) {
		c.JSON(200, gin.H{"blogs": []any{}, "topic_label": "unapproved-label"})
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v2/blog/topic-feed", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "unapproved-label") {
		t.Fatal("topic response bypassed anonymous policy boundary", w.Code, w.Body.String())
	}
}
