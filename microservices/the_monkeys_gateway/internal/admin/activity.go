package admin

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

var staffArticleID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

func (asc *AdminServiceClient) GetReferrals(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	section, item, window := params.Get("section"), params.Get("item"), c.DefaultQuery("range", "7d")
	if err != nil || len(params["section"]) > 1 || len(params["item"]) > 1 || len(params["range"]) > 1 ||
		(window != "24h" && window != "7d" && window != "30d") ||
		(section != "" || item != "") && !analytics.ReferralTarget(section, item) {
		c.JSON(400, gin.H{"error": "Invalid referral filter."})
		return
	}
	if asc.Activity != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		resp, err := asc.Activity.GetContentAnalytics(ctx, &pb.GetContentAnalyticsRequest{
			ContentType: "staff_referrals", ContentId: section, AuthorId: item, TimeRange: window,
		})
		fields := resp.GetAnalyticsSummary().GetFields()
		if err == nil && resp.GetStatusCode() == 200 && resp.GetError() == nil && fields["section"].GetStringValue() == section &&
			fields["range"].GetStringValue() == window && fields["sources"].GetListValue() != nil && fields["sections"].GetListValue() != nil {
			c.JSON(200, resp.AnalyticsSummary)
			return
		}
	}
	c.JSON(503, gin.H{"error": "Traffic sources unavailable"})
}

func (asc *AdminServiceClient) GetArticleActivity(c *gin.Context) {
	asc.staffReport(c, false)
}

func (asc *AdminServiceClient) GetActiveReaders(c *gin.Context) {
	asc.staffReport(c, true)
}

func (asc *AdminServiceClient) staffReport(c *gin.Context, readers bool) {
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	id := params.Get("article_id")
	if ids, ok := params["article_id"]; err != nil || ok && (len(ids) != 1 || !staffArticleID.MatchString(id)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Use one valid article ID."})
		return
	}
	kind := "staff_article_activity"
	if readers {
		kind = "staff_article_readers"
	}
	account := params.Get("account_id")
	if values, ok := params["account_id"]; ok && (!readers || len(values) != 1 || !staffArticleID.MatchString(account)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose one reader."})
		return
	}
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
		resp, err := asc.Activity.GetContentAnalytics(ctx, &pb.GetContentAnalyticsRequest{ContentType: kind, TimeRange: window, ContentId: id, AuthorId: account})
		if err == nil && resp.GetStatusCode() == 200 && resp.GetError() == nil && resp.GetAnalyticsSummary() != nil {
			// Older Activity instances ignore content_id and return site totals.
			if resp.AnalyticsSummary.Fields["article_id"].GetStringValue() != id {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Article breakdown unavailable"})
				return
			}
			if readers {
				asc.writeReaders(ctx, c, account, resp.AnalyticsSummary)
				return
			}
			c.JSON(http.StatusOK, resp.AnalyticsSummary)
			return
		}
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Activity unavailable"})
}
