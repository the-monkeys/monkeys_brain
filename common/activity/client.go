package activity

import (
	"strconv"
	"strings"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
)

// Both service protos already implement these getters. Keeping the contract
// here avoids importing either service or copying into an intermediate struct.
type ClientFields interface {
	GetIpAddress() string
	GetUserAgent() string
	GetAcceptLanguage() string
	GetAcceptEncoding() string
	GetDnt() string
	GetReferrer() string
	GetCountry() string
	GetIsBot() bool
	GetTrustScore() float64
	GetBrowserEngine() string
	GetUtmSource() string
	GetUtmMedium() string
	GetUtmCampaign() string
	GetUtmTerm() string
	GetUtmContent() string
	GetTimezone() string
	GetLanguages() []string
	GetJavascriptEnabled() bool
	GetRequestCount() int32
	GetConnectionType() string
	GetOrigin() string
	GetForwardedFor() string
	GetForwardedHost() string
	GetForwardedProto() string
	GetRealIp() string
	GetBrowser() string
	GetOs() string
	GetAccept() string
	GetVisitorId() string
	GetSessionId() string
	GetScreenResolution() string
	GetColorDepth() string
	GetTimezoneOffset() string
	GetDeviceType() string
}

// Client projects the existing Authz and Blog payloads into the queue schema.
func Client(c ClientFields, platform string, category pb.ActivityCategory) *pb.ClientInfo {
	auth := category == pb.ActivityCategory_CATEGORY_AUTHENTICATION
	bits := 32
	if auth {
		bits = 16
	}
	parse := func(raw string) int32 { n, _ := strconv.ParseInt(raw, 10, bits); return int32(n) }
	depth, err := strconv.ParseInt(c.GetColorDepth(), 10, bits)
	if auth && err != nil {
		depth = -1
	}
	out := &pb.ClientInfo{
		IpAddress:         c.GetIpAddress(),
		UserAgent:         c.GetUserAgent(),
		AcceptLanguage:    c.GetAcceptLanguage(),
		AcceptEncoding:    c.GetAcceptEncoding(),
		Dnt:               c.GetDnt(),
		Referer:           c.GetReferrer(),
		Country:           c.GetCountry(),
		IsBot:             c.GetIsBot(),
		TrustScore:        c.GetTrustScore(),
		BrowserEngine:     c.GetBrowserEngine(),
		UtmSource:         c.GetUtmSource(),
		UtmMedium:         c.GetUtmMedium(),
		UtmCampaign:       c.GetUtmCampaign(),
		UtmTerm:           c.GetUtmTerm(),
		UtmContent:        c.GetUtmContent(),
		Timezone:          c.GetTimezone(),
		Languages:         c.GetLanguages(),
		JavascriptEnabled: c.GetJavascriptEnabled(),
		RequestCount:      c.GetRequestCount(),
		Connection:        c.GetConnectionType(),
		Origin:            c.GetOrigin(),
		XForwardedFor:     c.GetForwardedFor(),
		XForwardedHost:    c.GetForwardedHost(),
		XForwardedProto:   c.GetForwardedProto(),
		XRealIp:           c.GetRealIp(),
		Browser:           c.GetBrowser(),
		Os:                c.GetOs(),
		Accept:            c.GetAccept(),
		VisitorId:         c.GetVisitorId(),
		XSessionId:        c.GetSessionId(),
		TimezoneOffset:    parse(c.GetTimezoneOffset()),
		ColorDepth:        int32(depth),
		Platform:          clientPlatform(platform, c.GetUserAgent()),
	}
	if parts := strings.Split(c.GetScreenResolution(), "x"); len(parts) == 2 {
		out.ScreenWidth, out.ScreenHeight = parse(parts[0]), parse(parts[1])
	}
	if auth {
		out.CfIpcountry = out.Country
	}
	device := strings.ToUpper(strings.TrimSpace(c.GetDeviceType()))
	if id, ok := pb.DeviceType_value["DEVICE_TYPE_"+device]; ok {
		out.DeviceType = pb.DeviceType(id)
	} else if !auth {
		out.DeviceType = pb.DeviceType_DEVICE_TYPE_UNKNOWN
	}
	return out
}

func clientPlatform(name, ua string) pb.Platform {
	if code, ok := pb.Platform_value[name]; ok && code != 0 {
		return pb.Platform(code)
	}
	ua = strings.ToLower(ua)
	switch {
	case strings.Contains(ua, "mobile"), strings.Contains(ua, "android"), strings.Contains(ua, "iphone"):
		return pb.Platform_PLATFORM_MOBILE
	case strings.Contains(ua, "tablet"), strings.Contains(ua, "ipad"):
		return pb.Platform_PLATFORM_TABLET
	default:
		return pb.Platform_PLATFORM_WEB
	}
}
