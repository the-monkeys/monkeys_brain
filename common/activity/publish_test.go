package activity

import (
	"encoding/json"
	"errors"
	"testing"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"google.golang.org/protobuf/proto"
)

type sendFunc func(string, string, []byte) error

func (f sendFunc) PublishMessage(exchange, key string, data []byte) error {
	return f(exchange, key, data)
}

func TestPublishPreservesActivityEnvelope(t *testing.T) {
	req := &pb.TrackActivityRequest{Action: "read_blog", ResourceId: "article", SessionId: "same-on-retry", ClientInfo: &pb.ClientInfo{VisitorId: "monthly"}}
	failure := errors.New("unavailable")
	calls := 0
	send := sendFunc(func(exchange, key string, data []byte) error {
		calls++
		var got pb.TrackActivityRequest
		if exchange != "test" || key != "activity.track" || json.Unmarshal(data, &got) != nil || !proto.Equal(&got, req) {
			t.Fatal("changed activity envelope")
		}
		if calls == 1 {
			return failure
		}
		return nil
	})
	if !errors.Is(Publish(send, "test", req), failure) || calls != 1 {
		t.Fatal("must propagate final error from connection manager without nested retries")
	}
	if err := Publish(send, "test", req); err != nil || calls != 2 {
		t.Fatal("explicit retry changed event")
	}
}
