// Package activity defines the wire format shared by the Activity queue and its producers.
package activity

import (
	"encoding/json"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"go.uber.org/zap"
)

const RoutingKey = "activity.track"

type Publisher interface {
	PublishMessage(exchange, key string, message []byte) error
}

// Publish keeps the existing JSON envelope. ConnManager already reconnects and
// retries once on error. Do not multiply those attempts when the broker is down.
func Publish(p Publisher, exchange string, event *pb.TrackActivityRequest) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return p.PublishMessage(exchange, RoutingKey, data)
}

// Send transfers ownership of event to the background publisher.
func Send(p Publisher, exchange string, log *zap.SugaredLogger, event *pb.TrackActivityRequest) {
	go func() {
		if err := Publish(p, exchange, event); err != nil {
			log.Errorf("activity publish failed: %v", err)
		}
	}()
}
