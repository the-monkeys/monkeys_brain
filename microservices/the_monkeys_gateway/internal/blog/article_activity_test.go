package blog

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/config"
)

func TestReadReceipt(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/article", nil)
	h := c.Request.Header
	h.Set("User-Agent", "Mozilla/5.0 (Linux; Android 13) Chrome/135.0 Mobile")
	h.Set("X-Visitor-ID", "guest-123")
	h.Set("X-Session-ID", "tab-1")
	h.Set("X-Forwarded-For", "81.2.69.27")
	h.Set("X-Real-IP", "81.2.69.27")
	c.Request.RemoteAddr = "172.35.4.9:12345"
	svc := &BlogServiceClient{config: &config.Config{JWT: config.JWT{SecretKey: "local-test-only"}}}
	now := time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)
	input := reading{Type: "article_open", Receipt: svc.issueRead(c, "a", now)}
	tick := now.Add(3 * time.Second)
	req, ok := svc.validateRead(c, "a", input, tick)
	if !ok || req.InteractionType != "read_blog" || req.ClientInfo.IpAddress != "" || req.ClientInfo.Os != "" || req.ClientInfo.UserAgent != "" {
		t.Fatalf("unexpected open: %v", req)
	}
	if _, ok := svc.validateRead(c, "b", input, tick); ok {
		t.Fatal("cross article")
	}
	if _, ok := svc.validateRead(c, "a", input, now); ok {
		t.Fatal("instant")
	}
	if _, ok := svc.validateRead(c, "a", input, now.Add(time.Hour)); ok {
		t.Fatal("expired")
	}
	c.Set("accountId", "other")
	if _, ok := svc.validateRead(c, "a", input, tick); ok {
		t.Fatal("account changed")
	}
	c.Set("accountId", "")
	input.Diagnostics = true
	input.Source = "https://example.com/private"
	if checked, _ := svc.validateRead(c, "a", input, tick); checked.ClientInfo.UtmSource != "" {
		t.Fatal("raw URL sent to Activity")
	}
	input.Source = "Social"
	retry, ok := svc.validateRead(c, "a", input, tick)
	if retry.ClientInfo.UtmSource != "Social" {
		t.Fatal("missing source category")
	}
	if !ok || retry.ClientInfo.SessionId != req.ClientInfo.SessionId || retry.ClientInfo.Os != "Android 13" || retry.ClientInfo.IpAddress != "172.35.4.0" {
		t.Fatal("diagnostics/retry")
	}
	for _, bad := range []reading{{Type: "read_blog", Receipt: input.Receipt}, {Type: "publish", Receipt: input.Receipt}, {Type: "read_duration", Duration: -1, Receipt: input.Receipt}, {Type: "read_duration", Duration: 45000, Receipt: input.Receipt}, {Type: "article_open", Receipt: input.Receipt + "x"}} {
		if _, ok := svc.validateRead(c, "a", bad, tick); ok {
			t.Errorf("accepted %s", bad.Type)
		}
	}
	input.Type = "read_duration"
	input.Duration = 2500
	if d, ok := svc.validateRead(c, "a", input, tick); !ok || d.ClientInfo.SessionId != req.ClientInfo.SessionId {
		t.Fatal("duration mismatch")
	}
	issue := func() string {
		other, _ := gin.CreateTestContext(httptest.NewRecorder())
		other.Request = c.Request
		return svc.issueRead(other, "a", now)
	}
	for k, v := range map[string]string{"DNT": "1", "Sec-GPC": "1", "Purpose": "prefetch", "X-Visitor-ID": "", "X-Session-ID": ""} {
		orig := h.Get(k)
		h.Set(k, v)
		if issue() != "" {
			t.Errorf("unexpected receipt for %s", k)
		}
		h.Set(k, orig)
	}
	for _, ua := range []string{"node", "Googlebot", "curl/8.0", "HeadlessChrome", ""} {
		h.Set("User-Agent", ua)
		if issue() != "" {
			t.Errorf("unexpected receipt for %q", ua)
		}
	}
}
