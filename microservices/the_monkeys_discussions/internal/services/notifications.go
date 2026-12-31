package services

import (
	"context"
	"encoding/json"
	"time"

	"github.com/the-monkeys/the_monkeys/common/interservice"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/rabbitmq"
	"go.uber.org/zap"
)

// DiscussionPublisher keeps broker reconnects off the write path. One bounded
// worker serves all requests, including while RabbitMQ is starting up.
func DiscussionPublisher(ctx context.Context, cfg config.RabbitMQ, log *zap.SugaredLogger) func(interservice.Message) {
	if len(cfg.Queues) <= 4 || len(cfg.RoutingKeys) < len(cfg.Queues) || cfg.RoutingKeys[4] == "" {
		log.Warn("Discussion notifications disabled: missing notification route")
		return nil
	}
	pending := make(chan interservice.Message, 128)
	go func() {
		var broker rabbitmq.Conn
		var queue string
		defer func() { broker.Close() }()
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-pending:
				payload, err := json.Marshal(msg)
				if err == nil {
					for attempt := 0; attempt < 4; attempt++ {
						if attempt > 0 {
							select {
							case <-ctx.Done():
								return
							case <-time.After(time.Second << (attempt - 1)):
							}
						}
						if broker.Channel == nil {
							broker, err = rabbitmq.GetConnContext(ctx, cfg)
							if err != nil {
								continue
							}
							queue, err = rabbitmq.DiscussionQueue(broker.Channel, cfg.Queues[4])
						}
						if err == nil {
							err = broker.PublishReliable("", queue, payload, 1)
						}
						if err == nil {
							break
						}
						broker.Close()
						broker = rabbitmq.Conn{}
					}
				}
				if err != nil {
					log.Warnw("Discussion publish failed", "trace_id", msg.TraceID, "correlation_id", msg.CorrelationId, "action", msg.Action, "err", err)
				}
			}
		}
	}()
	return func(msg interservice.Message) {
		select {
		case pending <- msg:
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
			log.Warnw("Discussion publish queue saturated", "action", msg.Action, "trace_id", msg.TraceID, "correlation_id", msg.CorrelationId)
		}
	}
}
