// Package analytics reduces request data before it enters the activity queue.
package analytics

import (
	"net/netip"
	"regexp"
	"strings"
)

// Network returns only an approximate network for public addresses. Do not
// collapse unknown or private networks into loopback (or identify households).
func Network(raw string) (scope, prefix string) {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "unknown", ""
	}
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return "loopback", ""
	case ip.IsPrivate():
		return "private", ""
	case !ip.IsGlobalUnicast():
		return "reserved", ""
	}
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	return "public", netip.PrefixFrom(ip, bits).Masked().Addr().String()
}

// TrafficSource admits a fixed category only, never a referrer string or URL.
func TrafficSource(category string) string {
	switch category {
	case "Monkeys", "Search", "Social", "Other site", "Direct or unknown":
		return category
	}
	return ""
}

var osMajor = regexp.MustCompile(`(?i)(?:CPU (?:iPhone )?OS |Android |Windows NT |Mac OS X )([0-9]{1,3})`)
var browserMajor = regexp.MustCompile(`(Edg(?:A|iOS)?|OPR|Firefox|FxiOS|CriOS|Chrome|Version)/([0-9]{1,3})`)

// These are reported families and major versions, never a model or an identity.
func Device(ua string) (device, os, browser string) {
	device, os, browser = "unknown", "unknown", "unknown"
	switch {
	case strings.Contains(ua, "iPad"):
		device, os = "tablet", "iOS"
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPod"):
		device, os = "mobile", "iOS"
	case strings.Contains(ua, "Android"):
		device, os = "tablet", "Android"
		if strings.Contains(ua, "Mobile") {
			device = "mobile"
		}
	case strings.Contains(ua, "Windows NT"):
		device, os = "desktop", "Windows NT"
	case strings.Contains(ua, "Macintosh"):
		device, os = "desktop", "macOS"
	case strings.Contains(ua, "Linux"):
		device, os = "desktop", "Linux"
	}
	if m := osMajor.FindStringSubmatch(ua); m != nil && os != "unknown" {
		os += " " + m[1]
	}
	for _, m := range browserMajor.FindAllStringSubmatch(ua, -1) {
		switch m[1] {
		case "Edg", "EdgA", "EdgiOS":
			browser = "Edge"
		case "OPR":
			browser = "Opera"
		case "Firefox", "FxiOS":
			browser = "Firefox"
		case "CriOS", "Chrome":
			browser = "Chrome"
		case "Version":
			if !strings.Contains(ua, "Safari/") {
				continue
			}
			browser = "Safari"
		}
		browser += " " + m[2]
	}
	return
}

// SplitVersion keeps multi-word families such as Windows NT intact.
func SplitVersion(label string) (string, string) {
	i := strings.LastIndexByte(label, ' ')
	if i > 0 && i+1 < len(label) && label[i+1] >= '0' && label[i+1] <= '9' {
		return label[:i], label[i+1:]
	}
	return label, ""
}
