package admin

import (
	"testing"
	"time"

	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/readdetail"
)

func TestExactActionPairing(t *testing.T) {
	v := readdetail.Visit{At: time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)}
	rows := []readdetail.Action{}
	for _, ref := range []string{"discussion_reply:wrong", "discussion_reply:first", "event_checkin:host", "group_created:g", "article_post:b", "article_post:b", "discussion_post:p", "event_created:e", ""} {
		rows = append(rows, readdetail.Action{Visit: v, Reference: ref})
	}
	entries := []*user.AdminActivityEntry{
		{Kind: "discussion_reply", Item: "p", ReplyRef: "first"},
		{Kind: "event_checkin", Item: "host"},
		{Kind: "group_created", Item: "g"},
		{Kind: "article_post", Item: "b"},
		{Kind: "discussion_post", Item: "p"},
		{Kind: "event_created", Item: "e"},
	}
	for _, e := range entries {
		e.Day = "2026-12-25"
	}
	entries[4].Day = "2026-12-24"
	result := pairActions(rows, entries)
	for i, want := range []int{-1, 0, -1, 2, -1, -1, -1, 5, -1} {
		idx := result[i].Entry
		if want < 0 && idx != nil || want >= 0 && (idx == nil || *idx != want) {
			t.Fatalf("action %d, expected entry %d", i, want)
		}
	}
	if pairActions(nil, nil) == nil {
		t.Fatal("empty success must remain distinct from an outage")
	}
}
