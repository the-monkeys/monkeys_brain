package analytics

import "testing"

func TestNetwork(t *testing.T) {
	for _, tc := range []struct{ ip, class, prefix string }{
		{"", "unknown", ""}, {"invalid", "unknown", ""}, {"::1", "loopback", ""}, {"127.0.0.42", "loopback", ""},
		{"10.0.0.2", "private", ""}, {"::ffff:192.168.0.3", "private", ""}, {"fd00::1", "private", ""},
		{"172.16.1.5", "private", ""}, {"172.31.0.1", "private", ""}, {"172.32.4.5", "public", "172.32.4.0"},
		{"172.1.0.1", "public", "172.1.0.0"}, {"2606:4700:4700::1111", "public", "2606:4700:4700::"},
	} {
		if c, p := Network(tc.ip); c != tc.class || p != tc.prefix {
			t.Errorf("%q: %s %s", tc.ip, c, p)
		}
	}
}

func TestVersionWithMultiWordFamily(t *testing.T) {
	for raw, want := range map[string][2]string{"Windows NT 10": {"Windows NT", "10"}, "Windows NT": {"Windows NT", ""}, "Safari 17": {"Safari", "17"}, "": {"", ""}} {
		if n, v := SplitVersion(raw); n != want[0] || v != want[1] {
			t.Fatal(raw, n, v)
		}
	}
}

func TestDevice(t *testing.T) {
	for _, tc := range []struct{ ua, device, os, browser string }{
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) Version/17.4 Mobile Safari/604.1", "mobile", "iOS 17", "Safari 17"},
		{"Mozilla/5.0 (Linux; Android 14) Chrome/122.0 Mobile Safari/537", "mobile", "Android 14", "Chrome 122"},
		{"Mozilla/5.0 (Windows NT 10.0) Chrome/122.0 Safari/537 Edg/123.0", "desktop", "Windows NT 10", "Edge 123"},
		{"", "unknown", "unknown", "unknown"},
	} {
		if d, o, b := Device(tc.ua); d != tc.device || o != tc.os || b != tc.browser {
			t.Errorf("%q: %s %s %s", tc.ua, d, o, b)
		}
	}
}
