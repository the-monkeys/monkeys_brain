package readdetail

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestActionCapture(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := New(nil, "")
	for _, mode := range []string{"consented", "reply", "private", "no consent", "guest", "invalid", "gpc", "dnt", "bot", "failed", "replayed", "cross-site", "studio", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			engine := gin.New()
			var got Action
			var ok bool
			engine.Use(func(c *gin.Context) {
				if mode != "guest" {
					c.Set("accountId", "actor")
				}
				c.Next()
				got, ok = actionFrom(c, store)
			})
			engine.POST("/api/v2/activity/actions/:action", BrowserAction)
			engine.POST("/api/v1/blog/publish/:blog_id", func(c *gin.Context) {
				if mode == "reply" {
					Created(c, "Replied to discussion", "discussion_reply:r2")
				}
				if mode == "replayed" {
					c.Header("Idempotency-Replayed", "true")
				}
				if mode == "failed" {
					c.Status(409)
				}
			})
			engine.POST("/private", func(c *gin.Context) {})
			path := "/api/v1/blog/publish/b1"
			if mode == "private" {
				path = "/private"
			}
			if mode == "studio" {
				path = "/api/v2/activity/actions/cover_download"
			}
			if mode == "unknown" {
				path = "/api/v2/activity/actions/discussion_reply"
			}
			req := httptest.NewRequest("POST", path, nil)
			req.RemoteAddr = "10.0.1.12:4231"
			req.Header.Set("X-Forwarded-For", "1.1.1.1")
			req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1")
			if mode != "no consent" {
				req.Header.Set("X-Monkeys-Activity-Details", "v1:Social")
			}
			switch mode {
			case "invalid":
				req.Header.Set("X-Monkeys-Activity-Details", "v1:https://site.invalid")
			case "gpc":
				req.Header.Set("Sec-GPC", "1")
			case "dnt":
				req.Header.Set("DNT", "1")
			case "bot":
				req.Header.Set("User-Agent", "Googlebot")
			case "cross-site":
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			engine.ServeHTTP(httptest.NewRecorder(), req)
			if ok != (mode == "consented" || mode == "reply" || mode == "studio") {
				t.Fatalf("captured=%v", ok)
			}
			if ok && (got.IP != "10.0.1.12" || got.Device == "" || got.OS == "" || got.Source != "Social" || got.Reported != (mode == "studio")) {
				t.Fatal(got)
			}
			if mode == "consented" && got.Reference != "article_post:b1" || mode == "reply" && got.Reference != "discussion_reply:r2" || mode == "studio" && got.Reference != "" {
				t.Fatal(got)
			}
		})
	}
}
