package groups

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/idempotency"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The backing group remains the permission, imagery and content boundary.
// Existing /groups/:slug management routes deliberately stay authoritative.
func registerOrganizationRouter(router *gin.Engine, client *GroupServiceClient, optionalAuth, requiredAuth gin.HandlerFunc, guards ...*idempotency.Guard) {
	base := router.Group("/api/v1/organizations", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Writer.Header().Add("Vary", "Authorization")
		c.Writer.Header().Add("Vary", "Cookie")
		c.Next()
	})
	base.GET("", optionalAuth, rateLimit(rateRead), client.ListOrganizations)
	base.GET("/mine", requiredAuth, rateLimit(rateRead), client.GetMyOrganizations)
	base.GET("/:slug", optionalAuth, rateLimit(rateRead), client.GetOrganization)
	base.POST("", requiredAuth, rateLimit(rateWrite), idempotency.Optional(guards).Handler(), client.CreateOrganization)
}

func (gsc *GroupServiceClient) organizationFailure(c *gin.Context, err error, action string) bool {
	if err == nil {
		return false
	}
	switch status.Code(err) {
	case codes.Unimplemented:
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "organization support is not available yet"})
	case codes.Internal, codes.Unknown:
		if gsc.log != nil {
			gsc.log.Errorw("organization request failed", "action", action, "err", err)
		}
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "could not complete organization request"})
	default:
		gsc.fail(c, err, action)
	}
	return true
}

func organizationUnavailable(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "organization support is not available yet"})
}

func (gsc *GroupServiceClient) CreateOrganization(c *gin.Context) {
	actor := accountID(c)
	if actor == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "sign in to create an organization"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	body, ok := bind[GroupBody](c)
	if !ok {
		return
	}
	res, err := gsc.Client.CreateOrganization(c.Request.Context(), &pb.CreateGroupReq{
		AccountId: actor, Name: body.Name, Description: body.Description, Visibility: body.Visibility,
		City: body.City, Region: body.Region, Country: body.Country, Timezone: body.Timezone,
		Latitude: body.Latitude, Longitude: body.Longitude, CoverImage: body.CoverImage,
		LogoImage: body.LogoImage, Topics: body.Topics, ClientInfo: clientInfo(c),
	})
	if gsc.organizationFailure(c, err, "create organization") {
		return
	}
	if res == nil || res.Group == nil || res.Error != "" {
		organizationUnavailable(c)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": res.Message, "organization": res.Group})
}

func (gsc *GroupServiceClient) GetOrganization(c *gin.Context) {
	res, err := gsc.Client.GetOrganization(c.Request.Context(), &pb.GetGroupReq{Slug: c.Param("slug"), AccountId: accountID(c), ClientInfo: clientInfo(c)})
	if gsc.organizationFailure(c, err, "get organization") {
		return
	}
	if res == nil || res.Group == nil || res.Error != "" {
		organizationUnavailable(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"organization": res.Group})
}

func organizationListRequest(c *gin.Context) *pb.ListGroupsReq {
	limit, offset := page(c)
	return &pb.ListGroupsReq{Limit: limit, Offset: offset, Status: "published", Query: c.Query("q"),
		Country: c.Query("country"), Region: c.Query("region"), City: c.Query("city"),
		Topics: c.QueryArray("topics"), AccountId: accountID(c), ClientInfo: clientInfo(c)}
}

func (gsc *GroupServiceClient) ListOrganizations(c *gin.Context) {
	res, err := gsc.Client.ListOrganizations(c.Request.Context(), organizationListRequest(c))
	if gsc.organizationFailure(c, err, "list organizations") {
		return
	}
	if res == nil || res.Error != "" {
		organizationUnavailable(c)
		return
	}
	groups := res.Groups
	if groups == nil {
		groups = []*pb.Group{}
	}
	c.JSON(http.StatusOK, gin.H{"organizations": groups, "total": res.Total})
}

func (gsc *GroupServiceClient) GetMyOrganizations(c *gin.Context) {
	actor := accountID(c)
	if actor == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "sign in to see your organizations"})
		return
	}
	limit, offset := page(c)
	req := &pb.ListGroupsReq{Limit: limit, Offset: offset, AccountId: actor, ClientInfo: clientInfo(c)}
	res, err := gsc.Client.GetUserOrganizations(c.Request.Context(), req)
	if gsc.organizationFailure(c, err, "list my organizations") {
		return
	}
	if res == nil || res.Error != "" {
		organizationUnavailable(c)
		return
	}
	groups := res.Groups
	if groups == nil {
		groups = []*pb.Group{}
	}
	c.JSON(http.StatusOK, gin.H{"organizations": groups, "total": res.Total})
}
