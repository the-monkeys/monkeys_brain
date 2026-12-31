package consumer

import (
	"context"
	"errors"
	"fmt"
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

// Outlive one send and its cleanup, but allow a crashed delivery to be reclaimed.
const pendingTTL = 7 * time.Second

var errPending = errors.New("alert delivery still pending")

type alertCache interface {
	SetNX(context.Context, string, interface{}, time.Duration) *redis.BoolCmd
	Del(context.Context, ...string) *redis.IntCmd
	Get(context.Context, string) *redis.StringCmd
	Set(context.Context, string, interface{}, time.Duration) *redis.StatusCmd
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
	// Retry only before the inbox is persisted. Recheck visibility on every attempt.
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			delay := time.Duration(1<<attempt) * 100 * time.Millisecond
			if errors.Is(err, errPending) {
				delay = pendingTTL
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		try, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = a.attempt(try, msg)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

func (a *DiscussionAlerts) attempt(ctx context.Context, msg models.TheMonkeysMessage) error {
	reply := msg.Action == constants.DISCUSSION_REPLY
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

	// A crash or failed cleanup can only leave a short lease. Extend the
	// deduplication window after FRN has actually persisted the inbox row.
	claimed, err := a.cache.SetNX(ctx, key, "pending", pendingTTL).Result()
	if err != nil {
		return fmt.Errorf("claim alert: %w", err)
	}
	if !claimed {
		state, err := a.cache.Get(ctx, key).Result()
		if err != nil {
			return fmt.Errorf("read alert claim: %w", err)
		}
		if state == "pending" {
			return errPending
		}
		return nil
	}
	params := frn.NotificationSendParams{
		UserID: recipient, Channel: "in_app", Category: constants.FRNCategorySocial,
		TemplateID: inApp, Priority: "normal", Data: data,
	}
	err = a.send(freerangenotify.WithEventID(ctx, msg.CorrelationId, params.Channel), params)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err != nil {
		if releaseErr := a.cache.Del(cleanup, key).Err(); releaseErr != nil {
			a.log.Warnw("Releasing alert claim failed", "trace_id", msg.TraceID, "correlation_id", msg.CorrelationId, "err", releaseErr)
		}
		return err
	}
	if extendErr := a.cache.Set(cleanup, key, "1", 24*time.Hour).Err(); extendErr != nil {
		a.log.Warnw("Extending alert claim failed", "trace_id", msg.TraceID, "correlation_id", msg.CorrelationId, "err", extendErr)
	}
	params.Channel, params.TemplateID = "sse", sse
	if err := a.send(freerangenotify.WithEventID(ctx, msg.CorrelationId, params.Channel), params); err != nil {
		a.log.Warnw("Inbox delivered but SSE refresh failed", "trace_id", msg.TraceID, "correlation_id", msg.CorrelationId, "err", err)
	}
	return nil
}
