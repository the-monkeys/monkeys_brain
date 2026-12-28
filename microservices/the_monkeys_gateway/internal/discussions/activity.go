package discussions

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	apb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	events "github.com/the-monkeys/the_monkeys/common/activity"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/activity"
)

// Resolve the usual reader access rules without loading a thread's replies.
func (c *Client) summary(ctx context.Context, id, account string) (*pb.Discussion, error) {
	res, err := c.svc.DiscussionSummary(ctx, &pb.DiscussionActionReq{PublicId: id, AccountId: account})
	return res.GetDiscussion(), err
}

func (c *Client) PublicStats(ctx context.Context, id string) (int32, int32, bool) {
	post, err := c.summary(ctx, id, "")
	if err != nil || post.GetPublicId() != id || post.GetStatus() != "visible" || post.GetAudience() == "group_only" {
		return 0, 0, false
	}
	return post.GetReplyCount(), post.GetLikeCount(), true
}

func (c *Client) TrackRead(ctx *gin.Context) {
	id := ctx.Param("id")
	ctx.Header("Cache-Control", "private, no-store")
	if ctx.GetHeader("Sec-Fetch-Site") == "cross-site" || ctx.GetHeader("Sec-GPC") == "1" {
		ctx.Status(204)
		return
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 1024)
	var in activity.Reading
	if ctx.ContentType() != "application/json" || ctx.ShouldBindJSON(&in) != nil {
		ctx.Status(400)
		return
	}
	req, ok := c.Recorder.Verify(ctx, id, in, time.Now())
	if !ok {
		ctx.Status(400)
		return
	}
	if c.Activity == nil || c.svc == nil {
		ctx.Status(503)
		return
	}
	call, cancel := context.WithTimeout(ctx.Request.Context(), 5*time.Second)
	defer cancel()
	post, err := c.summary(call, id, req.AccountId)
	if c.fail(ctx, err, "verify discussion access") {
		return
	}
	if post.GetPublicId() != id || post.GetStatus() != "visible" {
		ctx.Status(404)
		return
	}

	info := req.ClientInfo
	client := events.Client(info, info.Platform.String(), apb.ActivityCategory_CATEGORY_CONTENT)
	client.Os, client.OsVersion = analytics.SplitVersion(info.Os)
	client.Browser, client.BrowserVersion = analytics.SplitVersion(info.Browser)
	event := &apb.TrackActivityRequest{
		AccountId: req.AccountId, SessionId: info.SessionId, Action: req.InteractionType,
		Resource: "discussion", ResourceId: id, Category: apb.ActivityCategory_CATEGORY_CONTENT,
		DurationMs: req.DurationMs, ClientInfo: client, Success: true,
	}
	response, err := c.Activity.TrackActivity(call, event)
	if err != nil || response.GetStatusCode() != 200 || response.GetError() != nil {
		ctx.Status(503)
		return
	}
	if in.ReadDetails && in.Diagnostics && event.Action == analytics.Discussion.Open {
		if err := c.Recorder.ReadDetails.Record(ctx.Request, info.SessionId); err != nil {
			c.log.Warn("optional discussion diagnostics cache unavailable")
		}
	}
	ctx.Status(204)
}
