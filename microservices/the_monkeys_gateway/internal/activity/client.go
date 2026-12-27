package activity

import (
	"fmt"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
	"go.uber.org/zap"
	health "google.golang.org/grpc/health/grpc_health_v1"
)

func NewActivityServiceClient(cfg *config.Config, lg *zap.SugaredLogger) (pb.ActivityServiceClient, health.HealthClient) {
	addr := fmt.Sprintf("%s:%d", cfg.Microservices.TheMonkeysActivity, cfg.Microservices.ActivityPort)

	conn, err := utils.NewReadClient(addr)
	if err != nil {
		lg.Errorw("cannot create gRPC activity client", "err", err, "addr", addr)
		return nil, nil
	}

	lg.Debugw("configured activity client", "addr", addr)
	return pb.NewActivityServiceClient(conn), health.NewHealthClient(conn)
}
