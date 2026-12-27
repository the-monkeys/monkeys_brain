package activity

import (
	"testing"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	auth "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_authz/pb"
	blog "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
)

func TestClientProjection(t *testing.T) {
	a := &auth.ClientInfo{IpAddress: "127.0.0.1", SessionId: "a", DeviceType: "Mobile", Country: "UK", Platform: auth.Platform_PLATFORM_API}
	x := Client(a, a.Platform.String(), pb.ActivityCategory_CATEGORY_AUTHENTICATION)
	if x.IpAddress != a.IpAddress || x.XSessionId != "a" || x.DeviceType != pb.DeviceType_DEVICE_TYPE_MOBILE || x.CfIpcountry != "UK" || x.Platform != pb.Platform_PLATFORM_API || x.ColorDepth != -1 {
		t.Fatal("auth fields changed")
	}
	b := &blog.ClientInfo{DeviceType: "tablet", UserAgent: "iPad", Origin: "local", ScreenResolution: "1024x768", RequestCount: 2, TrustScore: 0.7, ForwardedHost: "example"}
	y := Client(b, b.Platform.String(), pb.ActivityCategory_CATEGORY_CONTENT)
	if y.ScreenWidth != 1024 || y.ScreenHeight != 768 || y.DeviceType != pb.DeviceType_DEVICE_TYPE_TABLET || y.Platform != pb.Platform_PLATFORM_TABLET || y.Origin != "local" || y.RequestCount != 2 || y.TrustScore != 0.7 || y.XForwardedHost != "example" || y.ColorDepth != 0 {
		t.Fatal("blog fields changed")
	}
}
