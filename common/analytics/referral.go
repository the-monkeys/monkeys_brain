package analytics

import (
	"regexp"
	"strings"
)

const ReferralAction = "page_referral"

var referralItem = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,159}$`)
var visitID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Section-level counters never accept page names, usernames or search terms.
func ReferralTarget(section, item string) bool {
	switch section {
	case "Articles", "Discussions", "Events", "Groups", "Topics", "Orbiter":
		if item == "" {
			return true
		}
		switch strings.ToLower(item) {
		case "invite", "edit", "new", "create", "requests", "members", "manage", "preview", "auth", "private":
			return false
		}
		return referralItem.MatchString(item)
	case "Studio":
		return item == "" || item == "magazine-cover" || item == "snapshot" || item == "cards"
	case "Home", "Following", "Search", "Learning", "Profiles", "Information", "Library", "Notifications":
		return item == ""
	}
	return false
}

func ValidReferral(section, item, source, id string) bool {
	if !ReferralTarget(section, item) || !visitID.MatchString(id) {
		return false
	}
	if feature, ok := strings.CutPrefix(source, "Monkeys / "); ok {
		return ReferralTarget(feature, "")
	}
	switch source {
	case "Google", "Bing", "DuckDuckGo", "Yahoo", "ChatGPT", "Perplexity", "Gemini", "Claude", "LinkedIn", "Facebook", "Instagram", "X", "Reddit", "WhatsApp", "YouTube", "Telegram", "Threads", "Monkeys", "Other site", "Direct or unknown":
		return true
	}
	return false
}
