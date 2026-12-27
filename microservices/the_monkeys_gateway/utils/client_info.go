package utils

import (
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	auth "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_authz/pb"
	blog "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	event "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_event/pb"
	group "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Each service has its own protobuf contract. Keep conversions typed and
// explicit so adding a request header cannot expand every service's payload.
func (c ClientInfo) Auth() *auth.ClientInfo {
	return &auth.ClientInfo{
		IpAddress:         c.IPAddress,
		Client:            c.ClientType,
		SessionId:         c.SessionID,
		VisitorId:         c.VisitorID,
		UserAgent:         c.UserAgent,
		Referrer:          c.Referrer,
		Platform:          auth.Platform(auth.Platform_value[c.Platform]),
		AcceptLanguage:    c.AcceptLanguage,
		AcceptEncoding:    c.AcceptEncoding,
		Dnt:               c.DNT,
		Timezone:          c.Timezone,
		ScreenResolution:  c.ScreenResolution,
		ColorDepth:        c.ColorDepth,
		DeviceMemory:      c.DeviceMemory,
		Languages:         c.Languages,
		Origin:            c.Origin,
		DeviceType:        c.DeviceType,
		Browser:           c.Browser,
		Accept:            c.Accept,
		Os:                c.Os,
		ForwardedFor:      c.ForwardedFor,
		ForwardedHost:     c.ForwardedHost,
		ForwardedProto:    c.ForwardedProto,
		Country:           c.Country,
		TimezoneOffset:    c.TimezoneOffset,
		UtmSource:         c.UTMSource,
		UtmMedium:         c.UTMMedium,
		UtmCampaign:       c.UTMCampaign,
		UtmContent:        c.UTMContent,
		UtmTerm:           c.UTMTerm,
		IsBot:             c.IsBot,
		TrustScore:        c.TrustScore,
		RequestCount:      int32(c.RequestCount),
		IsSecureContext:   c.IsSecureContext,
		ConnectionType:    c.ConnectionType,
		BrowserEngine:     c.BrowserEngine,
		JavascriptEnabled: c.JavaScriptEnabled,
		FirstSeen:         c.FirstSeen,
		LastSeen:          c.LastSeen,
		CollectedAt:       c.CollectedAt,
	}
}

func (c ClientInfo) Blog() *blog.ClientInfo {
	return &blog.ClientInfo{
		IpAddress:         c.IPAddress,
		UserAgent:         c.UserAgent,
		Referrer:          c.Referrer,
		Client:            c.ClientType,
		SessionId:         c.SessionID,
		VisitorId:         c.VisitorID,
		Platform:          blog.Platform(blog.Platform_value[c.Platform]),
		Origin:            c.Origin,
		RealIp:            c.RealIP,
		DeviceType:        c.DeviceType,
		Os:                c.Os,
		Accept:            c.Accept,
		Connection:        c.Connection,
		ForwardedFor:      c.ForwardedFor,
		ForwardedHost:     c.ForwardedHost,
		ForwardedProto:    c.ForwardedProto,
		AcceptLanguage:    c.AcceptLanguage,
		AcceptEncoding:    c.AcceptEncoding,
		Dnt:               c.DNT,
		Timezone:          c.Timezone,
		ScreenResolution:  c.ScreenResolution,
		ColorDepth:        c.ColorDepth,
		DeviceMemory:      c.DeviceMemory,
		Languages:         c.Languages,
		Country:           c.Country,
		TimezoneOffset:    c.TimezoneOffset,
		UtmSource:         c.UTMSource,
		UtmMedium:         c.UTMMedium,
		UtmCampaign:       c.UTMCampaign,
		UtmContent:        c.UTMContent,
		UtmTerm:           c.UTMTerm,
		IsBot:             c.IsBot,
		TrustScore:        c.TrustScore,
		RequestCount:      int32(c.RequestCount),
		IsSecureContext:   c.IsSecureContext,
		ConnectionType:    c.ConnectionType,
		BrowserEngine:     c.BrowserEngine,
		JavascriptEnabled: c.JavaScriptEnabled,
		FirstSeen:         c.FirstSeen,
		LastSeen:          c.LastSeen,
		CollectedAt:       c.CollectedAt,
		Browser:           c.Browser,
	}
}

func (c ClientInfo) Group() *group.ClientInfo {
	return &group.ClientInfo{
		IpAddress:  c.IPAddress,
		Client:     c.ClientType,
		SessionId:  c.SessionID,
		UserAgent:  c.UserAgent,
		Referrer:   c.Referrer,
		Platform:   c.Platform,
		Timezone:   c.Timezone,
		DeviceType: c.DeviceType,
		Os:         c.Os,
		Browser:    c.Browser,
	}
}

func (c ClientInfo) Event() *event.ClientInfo {
	return &event.ClientInfo{
		IpAddress:  c.IPAddress,
		Client:     c.ClientType,
		SessionId:  c.SessionID,
		UserAgent:  c.UserAgent,
		Referrer:   c.Referrer,
		Platform:   c.Platform,
		Timezone:   c.Timezone,
		DeviceType: c.DeviceType,
		Os:         c.Os,
		Browser:    c.Browser,
	}
}

func GetBlogPlatform(ctx *gin.Context) blog.Platform {
	return blog.Platform(blog.Platform_value[GetClientInfo(ctx).Platform])
}

func GetAuthPlatform(ctx *gin.Context) auth.Platform {
	return auth.Platform(auth.Platform_value[GetClientInfo(ctx).Platform])
}

func (c ClientInfo) AllowsRead() bool {
	ua := strings.ToLower(strings.TrimSpace(c.UserAgent))
	return !c.IsBot && !c.prefetch && c.DNT != "1" && ua != "" && ua != "node" &&
		!strings.HasPrefix(ua, "undici") && !strings.Contains(ua, "headless")
}

// Article intentionally does not inherit authentication or fingerprint fields.
func (c ClientInfo) Article(diagnostics bool) *blog.ClientInfo {
	out := &blog.ClientInfo{}
	if diagnostics {
		out.DeviceType, out.Os, out.Browser = analytics.Device(c.UserAgent)
		out.ConnectionType, out.IpAddress = analytics.Network(c.IPAddress)
		out.Platform = blog.Platform(blog.Platform_value[c.Platform])
	}
	if ref, err := url.Parse(c.Referrer); err == nil {
		out.Referrer = ref.Hostname()
	}
	return out
}
