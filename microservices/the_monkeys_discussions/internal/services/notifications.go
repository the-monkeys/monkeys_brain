package services

import (
	"context"
	"encoding/json"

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
		broker := rabbitmq.NewConnManager(cfg)
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-pending:
				payload, err := json.Marshal(msg)
				if err == nil {
					err = broker.PublishReliable(cfg.Exchange, cfg.RoutingKeys[4], payload, 2)
				}
				if err != nil {
					log.Warnw("Failed to enqueue discussion alert", "action", msg.Action, "err", err)
				}
			}
		}
	}()
	return func(msg interservice.Message) {
		select {
		case pending <- msg:
		default:
			log.Warnw("Discussion notification buffer full", "action", msg.Action)
		}
	}
}
