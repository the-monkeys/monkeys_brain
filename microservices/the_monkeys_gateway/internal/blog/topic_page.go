package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// GetTopicPage uses the existing metadata RPC with an explicit, versioned
// contract. An older blog image must fail visibly rather than return all posts.
func (asc *BlogServiceClient) GetTopicPage(c *gin.Context) {
	request := topicfeed.Request{Tags: c.QueryArray("tag"), Sense: c.Query("sense"), Cursor: c.Query("cursor"), Slug: c.Query("slug")}
	if c.Request.Method == http.MethodPost {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
		if c.ShouldBindJSON(&request) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"message": "invalid topic page filters"})
			return
		}
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(topicfeed.PageSize)))
	if err != nil || limit < 1 || limit > topicfeed.PageSize || request.Validate() != nil || len(c.Request.URL.RawQuery) > 65536 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid topic pagination"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), topicfeed.QueryTimeout+5*time.Second)
	defer cancel()
	options, _ := json.Marshal(topicfeed.Request{Sense: request.Sense, Cursor: request.Cursor, Slug: request.Slug})
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(topicfeed.MetadataKey, string(options))
	ctx = metadata.NewOutgoingContext(ctx, md)
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"message": "topic page unavailable"}) }
	if asc.Client == nil {
		unavailable()
		return
	}
	stream, err := asc.Client.GetBlogsMetadata(ctx, &pb.BlogListReq{Tags: request.Tags, Limit: int32(limit)}, grpc.MaxCallRecvMsgSize(32<<20))
	if err != nil {
		unavailable()
		return
	}
	message, err := stream.Recv()
	if err != nil || message == nil || len(message.Value) > 32<<20 {
		unavailable()
		return
	}
	var page topicfeed.Page
	if json.Unmarshal(rewriteV1StorageURLs(message.Value), &page) != nil || page.Version != topicfeed.Version || page.Blogs == nil || len(page.Blogs) > limit {
		unavailable()
		return
	}
	if page.NextCursor != "" {
		next := request
		next.Cursor = page.NextCursor
		if next.Validate() != nil || page.NextCursor == request.Cursor {
			unavailable()
			return
		}
	}
	if _, err := stream.Recv(); err != io.EOF || ctx.Err() != nil {
		unavailable()
		return
	}
	c.JSON(http.StatusOK, page)
}
