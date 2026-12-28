package utils

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
)

// NewReadClient keeps Blog and Activity reconnects within the stats request
// budget even when Elasticsearch takes minutes to recover. Retain gRPC jitter.
func NewReadClient(target string) (*grpc.ClientConn, error) {
	retry := backoff.DefaultConfig
	retry.MaxDelay = 3 * time.Second
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithConnectParams(grpc.ConnectParams{Backoff: retry, MinConnectTimeout: 4 * time.Second}))
}
