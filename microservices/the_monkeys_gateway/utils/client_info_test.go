package utils

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func clientRequest(ua string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/blog", nil)
	h := c.Request.Header
	h.Set("User-Agent", ua)
	h.Set("X-Platform", "PLATFORM_MOBILE")
	h.Set("X-Device", "mobile")
	h.Set("X-Session-ID", "session123")
	h.Set("X-Visitor-ID", "visitor123")
	h.Set("X-Forwarded-For", "172.7.3.46")
	return c
}

func TestClientInfoSingleCapture(t *testing.T) {
	c := clientRequest("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Version/17.0 Safari/604.1")
	a := GetClientInfo(c)
	c.Request.Header.Set("X-Session-ID", "changed")
	b := GetClientInfo(c)
	if a.SessionID != "session123" || b.SessionID != a.SessionID || b.VisitorID != "visitor123" || b.DeviceType != "mobile" {
		t.Fatal("inconsistent request identity")
	}
	if b.Blog().Platform.String() != b.Platform || b.Auth().Platform.String() != b.Platform || b.Event().Platform != b.Platform || b.Group().Platform != b.Platform || b.Blog().VisitorId != a.VisitorID || b.Auth().SessionId != a.SessionID {
		t.Fatal("platform or session mismatch")
	}
	if !b.AllowsRead() || b.Article(true).IpAddress != "172.7.3.0" || b.Article(true).UserAgent != "" || b.Article(false).Os != "" || b.Article(false).IpAddress != "" {
		t.Fatal("reader projection")
	}
	for _, header := range []string{"DNT", "Sec-GPC", "Sec-Purpose", "Purpose", "User-Agent"} {
		other := clientRequest("Mozilla/5.0")
		other.Request.Header.Set(header, map[string]string{"DNT": "1", "Sec-GPC": "1", "Purpose": "prefetch", "Sec-Purpose": "prefetch", "User-Agent": "Googlebot/2.1"}[header])
		if GetClientInfo(other).AllowsRead() {
			t.Fatal(header)
		}
	}
}

func TestArticleOmitsSameOriginReferrer(t *testing.T) {
	for _, ref := range []string{"http://172.8.1.42/", "https://[2001:db8::1234]/", "https://monkeys.com.co/"} {
		client := ClientInfo{Referrer: ref}
		if client.Article(false).Referrer != "" || client.Article(true).Referrer != "" || client.Blog().Referrer != ref {
			t.Fatal("referrer escaped the article boundary or changed legacy metadata")
		}
	}
}
