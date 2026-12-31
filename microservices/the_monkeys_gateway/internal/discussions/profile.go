package discussions

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"github.com/the-monkeys/the_monkeys/common/searchtext"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/profileread"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (c *Client) ListProfile(ctx *gin.Context) {
	c.participation(ctx, searchtext.Participation{Username: strings.TrimSpace(ctx.Param("username"))})
}

// Even for a signed-in viewer, only the vote and interaction state is personalized.
func (c *Client) Search(ctx *gin.Context) {
	c.participation(ctx, searchtext.Participation{Query: strings.TrimSpace(ctx.Query("q"))})
}

func (c *Client) participation(ctx *gin.Context, filter searchtext.Participation) {
	ctx.Header("Cache-Control", "private, no-store")
	tab := ctx.DefaultQuery("tab", "discussions")
	filter.Before = ctx.Query("before_id")
	if !filter.Valid() || (tab != "discussions" && tab != "replies") {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid discussion feed."})
		return
	}
	replies, search := tab == "replies", filter.Query != ""
	req := &pb.ListDiscussionsReq{AccountId: accountID(ctx), BeforePublicId: filter.Before, ProfileUsername: filter.Username, ProfileReplies: !search && replies, SearchQuery: filter.Query, SearchReplies: search && replies}
	budget := 2 * time.Second
	if search {
		budget = 5 * time.Second
	}
	rpc, cancel := context.WithTimeout(ctx.Request.Context(), budget)
	defer cancel()
	res, err := profileread.Do(rpc, &c.feed, func() (*pb.ListDiscussionsResp, error) { return c.svc.ListDiscussions(rpc, req) })
	if search && status.Code(err) == codes.DeadlineExceeded {
		ctx.AbortWithStatusJSON(http.StatusGatewayTimeout, gin.H{"error": "Discussion search timed out."})
		return
	}
	if c.fail(ctx, err, "list public discussions") {
		return
	}
	// During rolling upgrades, never substitute the legacy site feed.
	if res.GetSearchApplied() != search || res.GetSearchReplies() != req.SearchReplies || res.GetProfileUsername() != req.ProfileUsername || res.GetProfileReplies() != req.ProfileReplies {
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Discussion feed is temporarily unavailable."})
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
