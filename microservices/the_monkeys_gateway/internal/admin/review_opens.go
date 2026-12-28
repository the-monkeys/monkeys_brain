package admin

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	activity "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"google.golang.org/protobuf/types/known/structpb"
)

// A nil slice means the optional lookup failed. Missing or expired sessions
// leave an empty slot, never another visit's address.
func (asc *AdminServiceClient) reviewOpens(ctx context.Context, req *user.AdminActiveUsersReq, entries []*user.AdminActivityEntry) []gin.H {
	details := make([]gin.H, len(entries))
	var items []string
	for _, e := range entries {
		if (e.Kind == "article_read" || e.Kind == "discussion_read") && staffArticleID.MatchString(e.Item) {
			items = append(items, e.Item)
		}
	}
	if len(items) == 0 {
		return details
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	resp, err := asc.Activity.GetContentAnalytics(ctx, &activity.GetContentAnalyticsRequest{
		ContentType: "staff_review_opens", AuthorId: req.ReviewAccount, ContentId: strings.Join(items, ","), TimeRange: "24h",
	})
	f := resp.GetAnalyticsSummary().GetFields()
	rows := f["rows"].GetListValue()
	if err != nil || resp.GetStatusCode() != 200 || resp.GetError() != nil || f["account_id"].GetStringValue() != req.ReviewAccount || rows == nil || len(rows.Values) > 500 {
		return nil
	}
	matches := matchOpens(req, entries, rows.Values)
	if len(matches) == 0 {
		return details
	}
	ids := make([]string, len(matches))
	for i, m := range matches {
		ids[i] = m.open["session"].GetStringValue()
	}
	ips, err := asc.ReadDetails.Lookup(ctx, ids)
	if err != nil || len(ips) != len(ids) {
		return nil
	}
	for i, m := range matches {
		addr, _ := ips[i].(string)
		if row := visibleOpen(m.open, addr); row["ip"] != nil {
			details[m.position] = row
		}
	}
	return details
}

type matchedRead struct {
	position int
	open     map[string]*structpb.Value
}

// Use the first qualifying duration from the ranking, not the longest
// duration or an unrelated open of the same item later that day.
func matchOpens(req *user.AdminActiveUsersReq, entries []*user.AdminActivityEntry, rows []*structpb.Value) []matchedRead {
	type key struct{ kind, item, day string }
	first := map[key]int64{}
	for _, r := range req.Reads {
		if r.AccountId == req.ReviewAccount {
			first[key{r.Kind, r.Item, r.Day}] = r.FirstMs
		}
	}
	opens := map[string]map[string]*structpb.Value{}
	sessions := map[key]string{}
	for _, row := range rows {
		f := row.GetStructValue().GetFields()
		session, item, action := f["session"].GetStringValue(), f["item"].GetStringValue(), f["action"].GetStringValue()
		scope := analytics.Article
		if analytics.Discussion.IsRead(action) {
			scope = analytics.Discussion
		}
		if !f["signed"].GetBoolValue() || !strings.HasPrefix(session, scope.Prefix) || len(session) > 96 {
			continue
		}
		if action == scope.Open {
			opens[session] = f
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, f["at"].GetStringValue())
		ms := f["duration_ms"].GetNumberValue()
		if action != scope.Duration || err != nil || ms < 10000 || ms > 1800000 {
			continue
		}
		day := at.In(analytics.ActivityZone).Format(time.DateOnly)
		if first[key{action, item, day}] == at.UnixMilli() {
			k := key{scope.Name + "_read", item, day}
			if _, dup := sessions[k]; dup {
				session = ""
			}
			sessions[k] = session
		}
	}
	var matched []matchedRead
	for i, e := range entries {
		id := sessions[key{e.Kind, e.Item, e.Day}]
		if id != "" && opens[id]["item"].GetStringValue() == e.Item {
			matched = append(matched, matchedRead{i, opens[id]})
		}
	}
	return matched
}
