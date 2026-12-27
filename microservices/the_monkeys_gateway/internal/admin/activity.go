package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
)

func (asc *AdminServiceClient) GetArticleActivity(c *gin.Context) {
	window := c.DefaultQuery("range", "7d")
	switch window {
	case "24h", "7d", "30d":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose 24h, 7d or 30d."})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if asc.Activity != nil {
		resp, err := asc.Activity.GetContentAnalytics(ctx, &pb.GetContentAnalyticsRequest{ContentType: "staff_article_activity", TimeRange: window})
		if err == nil && resp.GetStatusCode() == 200 && resp.GetError() == nil && resp.GetAnalyticsSummary() != nil {
			c.JSON(http.StatusOK, resp.AnalyticsSummary)
			return
		}
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Activity unavailable"})
}
