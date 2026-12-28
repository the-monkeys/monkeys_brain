package activity

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
	"google.golang.org/protobuf/types/known/structpb"
)

// The public endpoint accepts one consented page arrival. It cannot query
// reports, supply account identity or record reward-eligible activity.
func Referral(client pb.ActivityServiceClient) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Sec-GPC") == "1" || c.GetHeader("Sec-Fetch-Site") == "cross-site" || !utils.GetClientInfo(c).AllowsRead() {
			c.Status(http.StatusNoContent)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512)
		var body struct {
			Section, Item, Source, Visit string
			Consent                      bool
		}
		if c.ContentType() != "application/json" || c.ShouldBindJSON(&body) != nil || !body.Consent || !analytics.ValidReferral(body.Section, body.Item, body.Source, body.Visit) {
			c.Status(http.StatusBadRequest)
			return
		}
		if client == nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		// A first write can wait for Elasticsearch to install the monthly mapping.
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		meta, _ := structpb.NewStruct(map[string]any{"signed": c.GetString("accountId") != ""})
		resp, err := client.TrackActivity(ctx, &pb.TrackActivityRequest{
			Action: analytics.ReferralAction, Resource: body.Section, ResourceId: body.Item, SessionId: body.Visit,
			ClientInfo: &pb.ClientInfo{UtmSource: body.Source}, Metadata: meta,
		})
		if err != nil || resp.GetStatusCode() != 200 || resp.GetError() != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusNoContent)
	}
}
