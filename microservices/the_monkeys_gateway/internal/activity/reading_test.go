package activity

import (
	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/config"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDiscussionReadsBoundToThreadAndViewer(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	h := c.Request.Header
	h.Set("User-Agent", "Mozilla/5.0 (Linux; Android 13) Chrome/135.0 Mobile")
	h.Set("X-Visitor-ID", "guest-123")
	h.Set("X-Session-ID", "tab-1")
	r := Recorder{Config: &config.Config{JWT: config.JWT{SecretKey: "local-test-only"}}, Scope: analytics.Discussion}
	now := time.Now()
	in := Reading{Receipt: r.Issue(c, "abc", now), Type: "discussion_open"}
	tick := now.Add(2 * time.Second)
	first, ok := r.Verify(c, "abc", in, tick)
	if !ok || first.InteractionType != "read_discussion" || !strings.HasPrefix(first.ClientInfo.SessionId, "d1-") {
		t.Fatal("open rejected")
	}
	retry, ok := r.Verify(c, "abc", in, tick)
	if !ok || retry.ClientInfo.SessionId != first.ClientInfo.SessionId {
		t.Fatal("retry double-counted")
	}
	if _, ok = r.Verify(c, "different", in, tick); ok {
		t.Fatal("wrong thread")
	}
	if _, ok = r.Verify(c, "abc", in, now); ok {
		t.Fatal("instant open")
	}
	if _, ok = r.Verify(c, "abc", in, tick.Add(time.Hour)); ok {
		t.Fatal("expired")
	}
	c.Set("accountId", "member")
	if _, ok = r.Verify(c, "abc", in, tick); ok {
		t.Fatal("different account")
	}
	c.Set("accountId", "")
	in.Type = "read_duration"
	in.Duration = 1500
	duration, ok := r.Verify(c, "abc", in, tick)
	if !ok || duration.InteractionType != "discussion_duration" || duration.ClientInfo.SessionId != first.ClientInfo.SessionId {
		t.Fatal("duration mismatch")
	}
	r.Scope = analytics.Article
	if _, ok = r.Verify(c, "abc", in, tick); ok {
		t.Fatal("accepted as article")
	}
}
