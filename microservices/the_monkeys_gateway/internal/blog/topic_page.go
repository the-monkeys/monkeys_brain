package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/moderation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// GetTopicPage uses the existing metadata RPC with an explicit, versioned
// contract. An older blog image must fail visibly rather than return all posts.
func (asc *BlogServiceClient) GetTopicPage(c *gin.Context) {
	var input struct {
		topicfeed.Request
		Limit *int `json:"limit"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid topic page filters"})
		return
	}
	request, limit := input.Request, topicfeed.PageSize
	if input.Limit != nil {
		limit = *input.Limit
	}
	publicCursor := request.Cursor
	request.Cursor = ""
	if limit < 1 || limit > topicfeed.PageSize || request.Validate() != nil || len(publicCursor) > maxPublicTopicCursor {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid topic pagination"})
		return
	}
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"message": "topic page unavailable"}) }
	aead, err := asc.topicCursorCipher()
	if err != nil {
		unavailable()
		return
	}
	if publicCursor != "" {
		request.Cursor, err = openTopicCursor(aead, publicCursor)
		if err != nil || request.Validate() != nil {
			c.JSON(http.StatusBadRequest, gin.H{"message": "invalid topic pagination"})
			return
		}
	}
	value, _ := c.Get(moderation.TopicPageFilterKey)
	filter, ok := value.(moderation.TopicPageFilter)
	if !ok || filter == nil {
		unavailable()
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), topicfeed.QueryTimeout+5*time.Second)
	defer cancel()
	options, _ := json.Marshal(topicfeed.Request{Sense: request.Sense, Cursor: request.Cursor, Slug: request.Slug, Catalog: request.Catalog, Search: request.Search})
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(topicfeed.MetadataKey, string(options))
	ctx = metadata.NewOutgoingContext(ctx, md)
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
	page.Blogs, err = filter(page.Blogs)
	if err != nil {
		unavailable()
		return
	}
	// Database candidates have passed static checks only. A legacy URL's
	// spelling can be claimed only by a row admitted by live anonymous policy.
	identity := request.CursorTopic()
	page.Topic = ""
	if request.Slug != "" {
		approved := make([]map[string]any, 0, len(page.Blogs))
		for _, row := range page.Blogs {
			for _, tag := range topicRowTags(row["tags"]) {
				if topicfeed.Slugify(tag) != request.Slug || identity != "" && topicLabelSpelling(tag) != topicLabelSpelling(identity) {
					continue
				}
				if identity == "" {
					identity = strings.TrimSpace(tag)
				}
				if page.Topic == "" {
					page.Topic = strings.TrimSpace(tag)
				}
				approved = append(approved, row)
				break
			}
		}
		page.Blogs = approved
	}
	if page.NextCursor != "" {
		next := request
		next.Cursor = page.NextCursor
		after, err := next.After()
		if err == nil {
			page.NextCursor, err = request.Continue(after, identity)
		}
		if err == nil {
			page.NextCursor, err = sealTopicCursor(aead, page.NextCursor)
		}
		if err != nil {
			unavailable()
			return
		}
	}
	c.JSON(http.StatusOK, page)
}

func topicLabelSpelling(label string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(label)), "-", " ")), " ")
}

func topicRowTags(value any) []string {
	if tags, ok := value.([]string); ok {
		return tags
	}
	var tags []string
	if values, ok := value.([]any); ok {
		for _, value := range values {
			if tag, ok := value.(string); ok {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}
