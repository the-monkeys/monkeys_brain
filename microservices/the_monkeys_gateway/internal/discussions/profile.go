package discussions

import (
	"context"
	"net/http"
	"strings"
	"time"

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
	writeParticipation(ctx, res, replies)
}

// Search is always public in scope, including when the viewer is a group member.
// Authentication only personalizes the normal vote and interaction state.
func (c *Client) Search(ctx *gin.Context) {
	ctx.Header("Cache-Control", "private, no-store")
	q, tab := strings.TrimSpace(ctx.Query("q")), ctx.DefaultQuery("tab", "discussions")
	cursor := ctx.Query("before_id")
	if len(q) > 256 || len([]rune(q)) < 2 || strings.ContainsRune(q, 0) || len(cursor) > 64 || (tab != "discussions" && tab != "replies") {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid discussion search."})
		return
	}
	replies := tab == "replies"
	rpc, cancel := context.WithTimeout(ctx.Request.Context(), 2*time.Second)
	defer cancel()
	res, err := c.svc.ListDiscussions(rpc, &pb.ListDiscussionsReq{
		SearchQuery: q, SearchReplies: replies, AccountId: accountID(ctx), BeforePublicId: cursor,
	})
	if c.fail(ctx, err, "search discussions") {
		return
	}
	if !res.GetSearchApplied() || res.GetSearchReplies() != replies {
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Discussion search is temporarily unavailable."})
		return
	}
	writeParticipation(ctx, res, replies)
}

func writeParticipation(ctx *gin.Context, res *pb.ListDiscussionsResp, replies bool) {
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
