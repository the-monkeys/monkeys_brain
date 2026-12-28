package blog

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/activity"
)

type reading = activity.Reading

func (asc *BlogServiceClient) recorder() activity.Recorder {
	return activity.Recorder{Config: asc.config, ReadDetails: asc.ReadDetails, Scope: analytics.Article}
}
func (asc *BlogServiceClient) issueRead(c *gin.Context, id string, now time.Time) string {
	return asc.recorder().Issue(c, id, now)
}
func (asc *BlogServiceClient) validateRead(c *gin.Context, id string, input reading, now time.Time) (*pb.TrackInteractionReq, bool) {
	return asc.recorder().Verify(c, id, input, now)
}
func (asc *BlogServiceClient) TrackBlogActivity(ctx *gin.Context) {
	id := ctx.Param("blog_id")
	var input reading
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 1024)
	if id == "" || ctx.ShouldBindJSON(&input) != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid activity"})
		return
	}
	// Old clients do not carry proof of an open. Do not accept their
	// self-reported times as validated reads or fail their page unloads.
	if input.Receipt == "" && (input.Type == "read_duration" || input.Type == "interaction" || input.Type == "") {
		ctx.JSON(http.StatusOK, gin.H{"success": false, "message": "unverified activity ignored"})
		return
	}
	req, ok := asc.validateRead(ctx, id, input, time.Now())
	if !ok {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid activity"})
		return
	}
	// Visibility and group membership can change after issuing the receipt.
	if !asc.acl().RequireCanViewPublished(ctx, id) {
		return
	}
	resp, err := asc.Client.TrackInteraction(ctx.Request.Context(), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "failed to track interaction"})
		return
	}
	if resp.Success && input.ReadDetails && input.Diagnostics && input.Type == "article_open" && ctx.GetHeader("Sec-GPC") != "1" {
		if err := asc.ReadDetails.Record(ctx.Request, req.ClientInfo.SessionId); err != nil {
			asc.log.Warn("optional article diagnostics cache unavailable")
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"success": resp.Success, "message": resp.Message})
}
