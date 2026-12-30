package consumer

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	frn "github.com/the-monkeys/freerangenotify/sdk/go/freerangenotify"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/database"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/freerangenotify"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/models"
	"go.uber.org/zap"
)

type alertCache interface {
	SetNX(context.Context, string, interface{}, time.Duration) *redis.BoolCmd
	Del(context.Context, ...string) *redis.IntCmd
}

type DiscussionAlerts struct {
	participants func(context.Context, string, string, string) (string, string, bool, error)
	cache        alertCache
	send         func(context.Context, frn.NotificationSendParams) error
	log          *zap.SugaredLogger
}

func NewDiscussionAlerts(db database.NotificationDB, cfg config.Redis, client *freerangenotify.Client, log *zap.SugaredLogger) *DiscussionAlerts {
	addr := cfg.Host
	if _, _, err := net.SplitHostPort(addr); err != nil && cfg.Port > 0 {
		addr = net.JoinHostPort(addr, strconv.Itoa(cfg.Port))
	}
	cache := redis.NewClient(&redis.Options{Addr: addr, DB: cfg.DB, Password: cfg.Password,
		PoolSize: 1, MaxRetries: -1, DialTimeout: 300 * time.Millisecond, ReadTimeout: 300 * time.Millisecond, WriteTimeout: 300 * time.Millisecond})
	return &DiscussionAlerts{db.DiscussionParticipants, cache, client.Send, log}
}

func (a *DiscussionAlerts) deliver(ctx context.Context, msg models.TheMonkeysMessage) error {
	reply := msg.Action == constants.DISCUSSION_REPLY
	if msg.AccountId == "" || msg.DiscussionID == "" || reply != (msg.ReplyID != "") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	actor, recipient, nested, err := a.participants(ctx, msg.AccountId, msg.DiscussionID, msg.ReplyID)
	if err != nil || actor == "" || recipient == "" || actor == recipient {
		return err
	}

	action := "like"
	inApp, sse := constants.FRNTplDiscussionLikeInApp, constants.FRNTplDiscussionLikeSSE
	key := "notifications:discussion:like:" + msg.DiscussionID + ":" + msg.AccountId
	data := map[string]any{"actor_name": actor, "discussion_id": msg.DiscussionID}
	if reply {
		key = "notifications:discussion:reply:" + msg.ReplyID
		data["reply_id"] = msg.ReplyID
		action = "comment"
		inApp, sse = constants.FRNTplDiscussionCommentInApp, constants.FRNTplDiscussionCommentSSE
		if nested {
			action = "reply"
			inApp, sse = constants.FRNTplDiscussionReplyInApp, constants.FRNTplDiscussionReplySSE
		}
	}
	data["discussion_action"] = action

	// Coalesce toggle spam across consumers, never two distinct comments.
	claimed, err := a.cache.SetNX(ctx, key, "1", 24*time.Hour).Result()
	if err != nil {
		a.log.Warn("Discussion deduplication unavailable")
	} else if !claimed {
		return nil
	}
	params := frn.NotificationSendParams{
		UserID: recipient, Channel: "in_app", Category: constants.FRNCategorySocial,
		TemplateID: inApp, Priority: "normal", Data: data,
	}
	if err = a.send(ctx, params); err != nil {
		if claimed {
			a.cache.Del(ctx, key)
		}
		return err
	}
	// The bell uses SSE only to refresh the persisted in-app list.
	params.Channel, params.TemplateID = "sse", sse
	return a.send(ctx, params)
}
