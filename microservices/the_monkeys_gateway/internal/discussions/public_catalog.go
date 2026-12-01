package discussions

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errInvalidCatalogQuery = errors.New("invalid catalogue query")
var publicCatalogID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// Mount before /:id. No optional authentication: this projection is anonymous
// even when a browser sends cookies or Authorization headers.
func registerPublicCatalog(read *gin.RouterGroup, c *Client) {
	read.GET("/public-catalog", c.PublicDiscussionCatalog)
}

func (c *Client) PublicDiscussionCatalog(ctx *gin.Context) {
	query, err := httpQuery(ctx)
	if err != nil {
		ctx.JSON(400, gin.H{"error": "Invalid public discussion cursor."})
		return
	}
	before := query
	if c.svc == nil {
		ctx.JSON(503, gin.H{"error": "Public discussion discovery is temporarily unavailable."})
		return
	}
	call, cancel := context.WithTimeout(ctx.Request.Context(), 30*time.Second)
	defer cancel()
	res, err := c.svc.PublicDiscussionCatalog(call, &pb.PublicDiscussionCatalogReq{BeforeId: before})
	if err != nil {
		code := http.StatusServiceUnavailable
		if status.Code(err) == codes.InvalidArgument {
			code = http.StatusBadRequest
		}
		ctx.JSON(code, gin.H{"error": "Public discussion discovery is temporarily unavailable."})
		return
	}
	if res == nil || len(res.DiscussionIds) > 1000 {
		ctx.JSON(503, gin.H{"error": "Invalid public discussion discovery response."})
		return
	}
	ids := make([]string, 0, len(res.DiscussionIds))
	seen := map[string]bool{}
	for _, id := range res.DiscussionIds {
		if !publicCatalogID.MatchString(id) || seen[id] || id == before {
			ctx.JSON(503, gin.H{"error": "Invalid public discussion discovery response."})
			return
		}
		ids = append(ids, id)
		seen[id] = true
	}
	body := gin.H{"discussion_ids": ids}
	if res.NextCursor != "" {
		if len(ids) != 1000 || res.NextCursor != ids[len(ids)-1] {
			ctx.JSON(503, gin.H{"error": "Invalid public discussion discovery response."})
			return
		}
		body["next_cursor"] = res.NextCursor
	}
	ctx.JSON(http.StatusOK, body)
}

func httpQuery(ctx *gin.Context) (string, error) {
	values, err := url.ParseQuery(ctx.Request.URL.RawQuery)
	if err != nil {
		return "", err
	}
	for key, v := range values {
		if key != "before_id" || len(v) != 1 || !publicCatalogID.MatchString(v[0]) {
			return "", errInvalidCatalogQuery
		}
	}
	return values.Get("before_id"), nil
}
