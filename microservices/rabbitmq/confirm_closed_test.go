package rabbitmq

import (
	"sync"
	"testing"
	"time"

	"github.com/streadway/amqp"
)

func TestClosedConfirmChannelStopsPublish(t *testing.T) {
	conn := Conn{pubMu: &sync.Mutex{}, confirmCh: make(chan amqp.Confirmation)}
	close(conn.confirmCh)
	done := make(chan error, 1)
	go func() { _, err := conn.publishAndWaitConfirm("", "", nil); done <- err }()
	select {
	case err := <-done:
		if err != amqp.ErrClosed {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("publisher stuck draining a closed channel")
	}
}
