package admin

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	activity "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Staff-only. Return the ranked aggregates, never the read identifiers.
func (asc *AdminServiceClient) MostActive(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	period := q.Get("period")
	if _, ok := analytics.PeriodStart(period, time.Now()); !ok || err != nil || len(q) != 1 || len(q["period"]) != 1 {
		c.JSON(400, gin.H{"error": "Choose today, week or month."})
		return
	}
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Cannot verify all activity right now."}) }
	if asc.Activity == nil || asc.Participation == nil {
		unavailable()
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 7*time.Second)
	defer cancel()
	data, err := asc.Activity.GetContentAnalytics(ctx, &activity.GetContentAnalyticsRequest{ContentType: "staff_active_users", TimeRange: period})
	fields := data.GetAnalyticsSummary().GetFields()
	reads := fields["reads"].GetListValue()
	at := int64(fields["as_of_ms"].GetNumberValue())
	if err != nil || data.GetStatusCode() != 200 || data.GetError() != nil || fields["period"].GetStringValue() != period || reads == nil || len(reads.Values) > analytics.MaxActiveReads || at <= 0 {
		unavailable()
		return
	}
	req := &user.AdminActiveUsersReq{Period: period, AsOfMs: at, Reads: make([]*user.AdminEngagedRead, 0, len(reads.Values))}
	for _, row := range reads.Values {
		f := row.GetStructValue().GetFields()
		req.Reads = append(req.Reads, &user.AdminEngagedRead{
			AccountId: f["account_id"].GetStringValue(), Item: f["item"].GetStringValue(), Day: f["day"].GetStringValue(), Kind: f["kind"].GetStringValue(),
		})
	}
	report, err := asc.Participation.AdminActiveUsers(ctx, req)
	if err != nil || report == nil || len(report.Members) > analytics.ActivityLimit || int(report.Total) < len(report.Members) || (report.Total > 0 && len(report.Members) == 0) {
		unavailable()
		return
	}
	asOf := time.UnixMilli(at).In(analytics.ActivityZone)
	from, _ := analytics.PeriodStart(period, asOf)
	if report.Members == nil {
		report.Members = []*user.AdminActiveMember{}
	}
	c.JSON(200, gin.H{"period": period, "from": from, "as_of": asOf, "members": report.Members, "total": report.Total})
}
