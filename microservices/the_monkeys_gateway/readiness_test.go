package main

import (
	"context"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	health "google.golang.org/grpc/health/grpc_health_v1"
	"net/http/httptest"
	"testing"
)

type healthStub struct {
	health.HealthClient
	serving bool
}

func (s healthStub) Check(ctx context.Context, _ *health.HealthCheckRequest, _ ...grpc.CallOption) (*health.HealthCheckResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		panic("unbounded probe")
	}
	if s.serving {
		return &health.HealthCheckResponse{Status: health.HealthCheckResponse_SERVING}, nil
	}
	return &health.HealthCheckResponse{}, nil
}
func TestReadiness(t *testing.T) {
	for _, state := range []struct {
		blog, activity bool
		want           int
	}{{false, true, 503}, {true, false, 503}, {true, true, 200}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/healthz", nil)
		readiness(healthStub{serving: state.blog}, healthStub{serving: state.activity})(c)
		if w.Code != state.want {
			t.Errorf("got %d for %+v", w.Code, state)
		}
	}
}
