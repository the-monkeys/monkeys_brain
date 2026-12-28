package admin

import (
	"context"
	"encoding/json"
	blog "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/homepage"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	activity "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

// Return evidence only for the selected member of the current top list.
func (asc *AdminServiceClient) MostActive(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	period, account := q.Get("period"), q.Get("account_id")
	fieldsExpected := 1
	if q.Has("account_id") {
		if len(q["account_id"]) != 1 || !staffArticleID.MatchString(account) {
			c.JSON(400, gin.H{"error": "Choose one ranked member."})
			return
		}
		fieldsExpected++
	}
	if q.Has("details") {
		if account == "" || len(q["details"]) != 1 || q.Get("details") != "1" {
			c.JSON(400, gin.H{"error": "Choose one ranked member for activity details."})
			return
		}
		fieldsExpected++
	}
	var offset int64
	if q.Has("offset") {
		n, parseErr := strconv.ParseInt(q.Get("offset"), 10, 32)
		if account == "" || len(q["offset"]) != 1 || parseErr != nil || n < 0 {
			c.JSON(400, gin.H{"error": "Invalid review offset."})
			return
		}
		offset = n
		fieldsExpected++
	}
	if _, ok := analytics.PeriodStart(period, time.Now()); !ok || err != nil || len(q) != fieldsExpected || len(q["period"]) != 1 {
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
	data, err := asc.Activity.GetContentAnalytics(ctx, &activity.GetContentAnalyticsRequest{ContentType: "staff_active_users", TimeRange: period, AuthorId: account})
	fields := data.GetAnalyticsSummary().GetFields()
	reads := fields["reads"].GetListValue()
	at := int64(fields["as_of_ms"].GetNumberValue())
	if err != nil || data.GetStatusCode() != 200 || data.GetError() != nil || fields["period"].GetStringValue() != period || reads == nil || len(reads.Values) > analytics.MaxActiveReads || at <= 0 {
		unavailable()
		return
	}
	req := &user.AdminActiveUsersReq{Period: period, AsOfMs: at, ReviewAccount: account, Offset: int32(offset), Reads: make([]*user.AdminEngagedRead, 0, len(reads.Values))}
	for _, row := range reads.Values {
		f := row.GetStructValue().GetFields()
		req.Reads = append(req.Reads, &user.AdminEngagedRead{
			AccountId: f["account_id"].GetStringValue(), Item: f["item"].GetStringValue(), Day: f["day"].GetStringValue(), Kind: f["kind"].GetStringValue(),
			FirstMs: int64(f["first_ms"].GetNumberValue()), LongestMs: int32(f["longest_ms"].GetNumberValue()), Occurrences: int32(f["occurrences"].GetNumberValue()),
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
	out := gin.H{"period": period, "from": from, "as_of": asOf, "members": report.Members, "total": report.Total}
	if account != "" {
		var selected *user.AdminActiveMember
		for _, m := range report.Members {
			if m.GetAccountId() == account {
				selected = m
				break
			}
		}
		if selected == nil {
			c.JSON(409, gin.H{"error": "This member is no longer in the ranking. Refresh the list."})
			return
		}
		total := int64(selected.ArticlesRead) + int64(selected.DiscussionsRead) + int64(selected.Posts) + int64(selected.Replies) + int64(selected.Community)
		if offset >= total {
			c.JSON(409, gin.H{"error": "This activity page has changed. Refresh the list."})
			return
		}
		if int64(len(report.Entries)) != min(total-offset, int64(analytics.ActivityLimit)) {
			unavailable()
			return
		}
		asc.reviewTitles(ctx, report.Entries)
		review := gin.H{"account_id": account, "offset": offset, "total": total, "entries": report.Entries}
		if q.Has("details") {
			details := asc.reviewOpens(ctx, req, report.Entries)
			review["details"] = details
			review["actions"] = asc.memberActions(ctx, account, report.Entries)
			if asc.logger != nil {
				asc.logger.Infow("staff requested member diagnostics", "actor", c.GetString("accountId"), "member", account, "offset", offset, "available", details != nil)
			}
		}
		for _, entry := range report.Entries {
			entry.ReplyRef = ""
		}
		out["review"] = review
	}
	c.JSON(200, out)
}

// Fetch the visible page's titles in one metadata request. Missing titles
// leave the public article ID visible and never change the score or add reads.
func (asc *AdminServiceClient) reviewTitles(ctx context.Context, entries []*user.AdminActivityEntry) {
	titles := make(map[string]string)
	ids := make([]string, 0)
	for _, e := range entries {
		if strings.HasPrefix(e.Kind, "article_") {
			if _, seen := titles[e.Item]; !seen {
				ids = append(ids, e.Item)
				titles[e.Item] = ""
			}
		}
	}
	if len(ids) == 0 || asc.Blogs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	stream, err := asc.Blogs.MetaGetBlogsByBlogIds(ctx, &blog.BlogListReq{BlogIds: ids, Limit: int32(len(ids))})
	if err != nil {
		return
	}
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		var page struct {
			Blogs []struct {
				ID    string `json:"blog_id"`
				Title string
			}
		}
		if err != nil || json.Unmarshal(msg.GetValue(), &page) != nil {
			return
		}
		for _, b := range page.Blogs {
			titles[b.ID] = homepage.PlainText(b.Title)
		}
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Kind, "article_") {
			e.Title = titles[e.Item]
		}
	}
}
