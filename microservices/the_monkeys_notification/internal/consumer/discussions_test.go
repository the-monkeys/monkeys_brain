package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"text/template"
	"time"

	"github.com/redis/go-redis/v9"
	frn "github.com/the-monkeys/freerangenotify/sdk/go/freerangenotify"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/models"
	"go.uber.org/zap"
)

type claims map[string]string

func (c claims) SetNX(_ context.Context, key string, _ interface{}, ttl time.Duration) *redis.BoolCmd {
	fresh := c[key] == ""
	if fresh && ttl == pendingTTL {
		c[key] = "pending"
	}
	return redis.NewBoolResult(fresh, nil)
}
func (c claims) Get(_ context.Context, key string) *redis.StringCmd {
	return redis.NewStringResult(c[key], nil)
}
func (c claims) Set(_ context.Context, key string, value interface{}, ttl time.Duration) *redis.StatusCmd {
	if ttl == 24*time.Hour {
		c[key] = value.(string)
	}
	return redis.NewStatusResult("OK", nil)
}
func (c claims) Del(_ context.Context, keys ...string) *redis.IntCmd {
	delete(c, keys[0])
	return redis.NewIntResult(1, nil)
}

func TestDiscussionRoutingAndDeduplication(t *testing.T) {
	seed, err := os.ReadFile("../../../../documents/frn-discussion-templates.seed.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Templates []struct{ Name, Channel, Locale, Subject, Body string }
	}
	if err := json.Unmarshal(seed, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Templates) != 6 {
		t.Fatal("expected exactly three in-app and three SSE templates")
	}
	var deliveries []frn.NotificationSendParams
	alerts := DiscussionAlerts{
		participants: func(_ context.Context, actor, post, reply string) (string, string, bool, error) {
			if post != "visible" {
				return "", "", false, nil
			}
			if reply == "nested" {
				return actor, "parent", true, nil
			}
			return actor, "owner", false, nil
		},
		cache: claims{}, log: zap.NewNop().Sugar(),
		send: func(_ context.Context, p frn.NotificationSendParams) error {
			deliveries = append(deliveries, p)
			return nil
		},
	}
	ctx := context.Background()
	msg := models.TheMonkeysMessage{Action: constants.DISCUSSION_LIKE, DiscussionID: "visible", AccountId: "alice", Username: "untrusted", Email: "private"}
	deliver := func() {
		t.Helper()
		if err := alerts.deliver(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	deliver()
	deliver()
	msg.AccountId = "owner"
	deliver()
	msg.AccountId = "bob"
	deliver()
	msg.Action = constants.DISCUSSION_REPLY
	deliver() // missing reply ID
	msg.ReplyID = "first"
	deliver()
	deliver()
	msg.ReplyID = "second"
	deliver()
	msg.ReplyID = "nested"
	deliver()
	msg.AccountId = "parent"
	deliver()
	msg.DiscussionID = "hidden"
	msg.ReplyID = "hidden"
	deliver()
	if len(deliveries) != 10 {
		t.Fatalf("%d sends", len(deliveries))
	}
	for i, want := range []struct{ action, author, to, id string }{
		{"like", "alice", "owner", ""}, {"like", "bob", "owner", ""},
		{"comment", "bob", "owner", "first"}, {"comment", "bob", "owner", "second"}, {"reply", "bob", "parent", "nested"},
	} {
		for j, ch := range []string{"in_app", "sse"} {
			p := deliveries[2*i+j]
			if p.Channel != ch || p.UserID != want.to || p.Data["actor_name"] != want.author || p.Data["discussion_action"] != want.action || p.Data["discussion_id"] != "visible" || p.Title != "" || p.Body != "" || p.Category != "social" {
				t.Fatalf("wrong alert: %+v", p)
			}
			name := "discussion_" + want.action + "_" + strings.ReplaceAll(ch, "_", "")
			if p.TemplateID != name {
				t.Fatalf("expected %s, got %s", name, p.TemplateID)
			}
			var rendered strings.Builder
			for _, tpl := range catalog.Templates {
				if tpl.Name == name && tpl.Channel == ch && tpl.Locale == "en" && tpl.Subject != "" {
					body, err := template.New(name).Option("missingkey=error").Parse(tpl.Body)
					if err != nil {
						t.Fatal(err)
					}
					if err := body.Execute(&rendered, p.Data); err != nil {
						t.Fatal(err)
					}
				}
			}
			suffix := map[string]string{"like": " liked your discussion", "comment": " commented on your discussion", "reply": " replied to your comment"}
			if rendered.String() != "@"+want.author+suffix[want.action] {
				t.Fatalf("missing or incorrect %s: %q", name, rendered.String())
			}
			if want.id != "" && p.Data["reply_id"] != want.id {
				t.Fatal("wrong reply")
			}
			if len(p.Data) > 4 {
				t.Fatal("unexpected metadata")
			}
		}
	}
}

func TestDiscussionClaimAfterDeliveryFailure(t *testing.T) {
	for _, fail := range []string{"in_app", "sse"} {
		cache := claims{}
		alerts := DiscussionAlerts{cache: cache, log: zap.NewNop().Sugar(), participants: func(context.Context, string, string, string) (string, string, bool, error) {
			return "alice", "owner", false, nil
		}, send: func(_ context.Context, p frn.NotificationSendParams) error {
			if p.Channel == fail {
				return errors.New("send failed")
			}
			return nil
		}}
		err := alerts.deliver(context.Background(), models.TheMonkeysMessage{AccountId: "actor", DiscussionID: "post", Action: constants.DISCUSSION_LIKE})
		if (err != nil) != (fail == "in_app") || (len(cache) == 0) != (fail == "in_app") {
			t.Fatalf("claim state after failing %s: %v", fail, cache)
		}
	}
}

type failingRelease struct {
	claims
	live    bool
	expires time.Time
}

// Model Redis expiry on access, in the same goroutine as the retry.
func (c *failingRelease) SetNX(ctx context.Context, key string, value any, ttl time.Duration) *redis.BoolCmd {
	if c.claims[key] == "pending" && !time.Now().Before(c.expires) {
		delete(c.claims, key)
	}
	result := c.claims.SetNX(ctx, key, value, ttl)
	if result.Val() {
		c.expires = time.Now().Add(ttl)
	}
	return result
}

func (c *failingRelease) Del(ctx context.Context, keys ...string) *redis.IntCmd {
	_, bounded := ctx.Deadline()
	c.live = ctx.Err() == nil && bounded
	return redis.NewIntResult(0, errors.New("redis unavailable"))
}

func TestAlertRecovery(t *testing.T) {
	msg := models.TheMonkeysMessage{AccountId: "actor", DiscussionID: "thread", Action: constants.DISCUSSION_LIKE}
	var lookups, writes, refreshes int
	a := DiscussionAlerts{cache: claims{}, log: zap.NewNop().Sugar(),
		participants: func(context.Context, string, string, string) (string, string, bool, error) {
			lookups++
			if lookups == 1 {
				return "", "", false, context.DeadlineExceeded
			}
			return "alice", "bob", false, nil
		},
		send: func(_ context.Context, p frn.NotificationSendParams) error {
			if p.Channel == "sse" {
				refreshes++
				return context.DeadlineExceeded
			}
			writes++
			if writes == 1 {
				return context.DeadlineExceeded
			}
			return nil
		}}
	for i := 0; i < 2; i++ {
		if err := a.deliver(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 2 || refreshes != 1 {
		t.Fatalf("writes %d, refreshes %d", writes, refreshes)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := &failingRelease{claims: claims{}}
	a.cache = cache
	a.send = func(context.Context, frn.NotificationSendParams) error { cancel(); return context.DeadlineExceeded }
	if err := a.attempt(ctx, msg); err == nil || !cache.live {
		t.Fatal("cleanup needs an independent deadline")
	}
	for _, state := range cache.claims {
		if state != "pending" {
			t.Fatal("failed claim treated as delivered")
		}
	}
	if err := a.attempt(context.Background(), msg); err == nil {
		t.Fatal("pending delivery must not be acknowledged")
	}
}

func TestFailedCleanupRecoversAfterLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &failingRelease{claims: claims{}}
		sends := 0
		a := DiscussionAlerts{cache: c, log: zap.NewNop().Sugar(),
			participants: func(context.Context, string, string, string) (string, string, bool, error) {
				return "a", "b", false, nil
			},
			send: func(_ context.Context, p frn.NotificationSendParams) error {
				sends++
				if sends == 1 {
					return context.DeadlineExceeded
				}
				return nil
			}}
		if err := a.deliver(t.Context(), models.TheMonkeysMessage{AccountId: "a", Action: constants.DISCUSSION_LIKE, DiscussionID: "x"}); err != nil || sends != 3 {
			t.Fatalf("delivery attempts %d: %v", sends, err)
		}
	})
}
