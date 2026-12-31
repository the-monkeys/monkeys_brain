package discussions

import (
	"context"
	"github.com/the-monkeys/the_monkeys/common/searchtext"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/readdetail"
	"google.golang.org/grpc/metadata"
)

func accountID(ctx *gin.Context) string {
	id, _ := ctx.Get("accountId")
	s, _ := id.(string)
	return s
}

type fileBody struct {
	StorageKey  string `json:"storage_key"`
	ContentType string `json:"content_type"`
}

type createBody struct {
	PollOptions  []string   `json:"poll_options"`
	PollMultiple bool       `json:"poll_multiple"`
	Body         string     `json:"body"`
	Audience     string     `json:"audience"`
	Files        []fileBody `json:"files"`
}

type replyBody struct {
	Body          string `json:"body"`
	ParentReplyID string `json:"parent_reply_id"`
}

type editBody struct {
	Body string `json:"body"`
}

func (c *Client) CreateDiscussion(ctx *gin.Context) {
	c.create(ctx, "")
}

func (c *Client) CreateGroupDiscussion(ctx *gin.Context) {
	c.create(ctx, ctx.Param("slug"))
}

func (c *Client) create(ctx *gin.Context, slug string) {
	var body createBody
	if err := ctx.ShouldBindJSON(&body); err != nil {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Send a discussion body."})
		return
	}
	files := make([]*pb.DiscussionFile, 0, len(body.Files))
	for _, f := range body.Files {
		files = append(files, &pb.DiscussionFile{StorageKey: f.StorageKey, ContentType: f.ContentType})
	}
	create := c.svc.CreateDiscussion
	if body.PollOptions != nil {
		create = c.svc.CreatePoll
	}
	res, err := create(ctx, &pb.CreateDiscussionReq{
		PollOptions:  body.PollOptions,
		PollMultiple: body.PollMultiple,
		AccountId:    accountID(ctx),
		GroupSlug:    slug,
		Body:         body.Body,
		Audience:     body.Audience,
		Files:        files,
	})
	if c.fail(ctx, err, "create discussion") {
		return
	}
	readdetail.Created(ctx, "Started discussion", "discussion_post:"+res.GetDiscussion().GetPublicId())
	ctx.JSON(http.StatusCreated, res.GetDiscussion())
}

func (c *Client) ListDiscussions(ctx *gin.Context) {
	c.list(ctx, "")
}

func (c *Client) ListFollowingDiscussions(ctx *gin.Context) {
	ctx.Header("Cache-Control", "private, no-store")
	if accountID(ctx) == "" {
		ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Log in to see discussions from people you follow."})
		return
	}
	c.listScope(ctx, "", true)
}

func (c *Client) ListGroupDiscussions(ctx *gin.Context) {
	c.list(ctx, ctx.Param("slug"))
}

func (c *Client) list(ctx *gin.Context, slug string) {
	c.listScope(ctx, slug, false)
}

func (c *Client) listScope(ctx *gin.Context, slug string, followingOnly bool) {
	res, err := c.svc.ListDiscussions(ctx, &pb.ListDiscussionsReq{
		AccountId:      accountID(ctx),
		GroupSlug:      slug,
		BeforePublicId: ctx.Query("before_id"),
		FollowingOnly:  followingOnly,
	})
	if c.fail(ctx, err, "list discussions") {
		return
	}
	if followingOnly && !res.GetFollowingOnly() {
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Your following discussions are temporarily unavailable. Please try again."})
		return
	}
	ctx.Header("Cache-Control", "private, no-store")
	ctx.JSON(http.StatusOK, gin.H{"discussions": res.GetDiscussions()})
}

func (c *Client) GetDiscussion(ctx *gin.Context) {
	target := ctx.Query("reply_id")
	if !searchtext.ValidDiscussionID(target) {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid reply ID."})
		return
	}
	rpc, cancel := context.WithTimeout(ctx.Request.Context(), 3*time.Second)
	defer cancel()
	res, err := c.svc.GetDiscussion(rpc, &pb.DiscussionActionReq{
		TargetReplyId: target,
		AccountId:     accountID(ctx),
		PublicId:      ctx.Param("id"),
	})
	if c.fail(ctx, err, "get discussion") {
		return
	}
	post := res.GetDiscussion()
	if post.GetPublicId() == ctx.Param("id") && post.GetStatus() == "visible" {
		if stamp := c.Recorder.Issue(ctx, post.PublicId, time.Now()); stamp != "" {
			ctx.Header("Cache-Control", "private, no-store")
			ctx.Header("X-Discussion-Receipt", stamp)
		}
	}
	ctx.JSON(http.StatusOK, post)
}

func (c *Client) DeleteDiscussion(ctx *gin.Context) {
	c.remove(ctx, false)
}

func (c *Client) HideDiscussion(ctx *gin.Context) {
	c.remove(ctx, true)
}

func (c *Client) remove(ctx *gin.Context, hide bool) {
	callCtx := ctx.Request.Context()
	if hide {
		callCtx = metadata.AppendToOutgoingContext(callCtx, discussionActionHeader, discussionActionHide)
	}
	res, err := c.svc.DeleteDiscussion(callCtx, &pb.DiscussionActionReq{
		AccountId: accountID(ctx),
		PublicId:  ctx.Param("id"),
	})
	action := "delete discussion"
	if hide {
		action = "hide discussion"
	}
	if c.fail(ctx, err, action) {
		return
	}
	ctx.JSON(http.StatusOK, res.GetDiscussion())
}

func (c *Client) ReplyToDiscussion(ctx *gin.Context) {
	var body replyBody
	if err := ctx.ShouldBindJSON(&body); err != nil {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Send a reply."})
		return
	}
	res, err := c.svc.ReplyToDiscussion(ctx, &pb.ReplyDiscussionReq{
		AccountId:      accountID(ctx),
		PublicId:       ctx.Param("id"),
		ParentPublicId: body.ParentReplyID,
		Body:           body.Body,
	})
	if c.fail(ctx, err, "reply to discussion") {
		return
	}
	readdetail.Created(ctx, "Replied to discussion", "discussion_reply:"+res.GetReply().GetPublicId())
	ctx.JSON(http.StatusCreated, res.GetReply())
}

func (c *Client) LikeDiscussion(ctx *gin.Context) {
	res, err := c.svc.LikeDiscussion(ctx, &pb.DiscussionActionReq{
		AccountId: accountID(ctx),
		PublicId:  ctx.Param("id"),
	})
	if c.fail(ctx, err, "like discussion") {
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"liked": res.GetLiked()})
}

func (c *Client) EditDiscussion(ctx *gin.Context) {
	var body editBody
	if err := ctx.ShouldBindJSON(&body); err != nil {
		ctx.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Send the updated discussion."})
		return
	}
	res, err := c.svc.EditDiscussion(ctx, &pb.EditDiscussionReq{
		AccountId: accountID(ctx),
		PublicId:  ctx.Param("id"),
		Body:      body.Body,
	})
	if c.fail(ctx, err, "edit discussion") {
		return
	}
	ctx.JSON(http.StatusOK, res.GetDiscussion())
}
func (c *Client) VoteDiscussion(ctx *gin.Context) {
	ctx.Header("Cache-Control", "private, no-store")
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 256)
	var input struct {
		Position  int32   `json:"position"`
		Positions []int32 `json:"positions"`
	}
	if ctx.ShouldBindJSON(&input) != nil || (input.Position != 0 && len(input.Positions) > 0) || (input.Position == 0 && len(input.Positions) == 0) || input.Position < 0 || input.Position > 6 || len(input.Positions) > 6 {
		ctx.JSON(400, gin.H{"error": "Choose an available option."})
		return
	}
	res, err := c.svc.VoteDiscussion(ctx, &pb.VoteDiscussionReq{AccountId: accountID(ctx), PublicId: ctx.Param("id"), Position: input.Position, Positions: input.Positions})
	if c.fail(ctx, err, "vote on discussion") {
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"poll": res.GetDiscussion().GetPoll(), "poll_voters": res.GetDiscussion().GetPollVoters()})
}
