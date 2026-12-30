package discussions

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
)

func (c *Client) ListProfile(ctx *gin.Context) {
	ctx.Header("Cache-Control", "private, no-store")
	username := strings.TrimSpace(ctx.Param("username"))
	tab := ctx.DefaultQuery("tab", "discussions")
	if username == "" || len(username) > 255 || (tab != "discussions" && tab != "replies") {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid profile feed."})
		return
	}
	replies := tab == "replies"
	res, err := c.svc.ListDiscussions(ctx.Request.Context(), &pb.ListDiscussionsReq{
		ProfileUsername: username, ProfileReplies: replies, AccountId: accountID(ctx), BeforePublicId: ctx.Query("before_id"),
	})
	if c.fail(ctx, err, "list profile discussions") {
		return
	}
	// Old services ignore the profile fields and would otherwise return the site feed.
	if res.GetProfileUsername() != username || res.GetProfileReplies() != replies {
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Profile discussions are temporarily unavailable."})
		return
	}
	items := res.GetDiscussions()
	var next string
	if len(items) == 20 {
		last := items[len(items)-1]
		if !replies {
			next = last.GetPublicId()
		} else if len(last.GetReplies()) == 1 {
			next = last.Replies[0].GetPublicId()
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"discussions": items, "next_cursor": next})
}
