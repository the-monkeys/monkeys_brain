package admin

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	activity "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/readdetail"
)

type actionDetail struct {
	readdetail.Visit
	Entry *int `json:"entry,omitempty"`
}

// A member who used only Studio may have no reward score.
func (asc *AdminServiceClient) MemberActions(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	q := c.Request.URL.Query()
	account := q.Get("account_id")
	if len(q) != 1 || len(q["account_id"]) != 1 || !staffArticleID.MatchString(account) {
		c.JSON(400, gin.H{"error": "Choose one member."})
		return
	}
	actions := asc.memberActions(c.Request.Context(), account, nil)
	if actions == nil {
		c.JSON(503, gin.H{"error": "Activity details unavailable."})
		return
	}
	asc.logger.Infow("staff requested member actions", "actor", c.GetString("accountId"), "member", account, "count", len(actions))
	c.JSON(200, gin.H{"account_id": account, "actions": actions})
}

func (asc *AdminServiceClient) memberActions(ctx context.Context, account string, entries []*user.AdminActivityEntry) []actionDetail {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	rows, err := asc.ReadDetails.Recent(ctx, account)
	if err != nil {
		return nil
	}
	details := pairActions(rows, entries)
	networks := map[string][]int{}
	var prefixes []string
	for i, a := range details {
		if scope, prefix := analytics.Network(a.IP); scope == "public" {
			if networks[prefix] == nil {
				prefixes = append(prefixes, prefix)
			}
			networks[prefix] = append(networks[prefix], i)
		}
	}
	if len(prefixes) > 0 && asc.Activity != nil {
		// A missing database must not block all other evidence.
		resp, err := asc.Activity.GetContentAnalytics(ctx, &activity.GetContentAnalyticsRequest{ContentType: "staff_action_places", TimeRange: strings.Join(prefixes, ",")})
		if err == nil && resp.GetStatusCode() == 200 {
			for prefix, positions := range networks {
				place := resp.GetAnalyticsSummary().GetFields()[prefix].GetStructValue().GetFields()
				for _, i := range positions {
					details[i].City = place["city"].GetStringValue()
					details[i].Country = place["country"].GetStringValue()
				}
			}
		}
	}
	return details
}

// Join by the specific successful write, never by the nearest timestamp.
// A host check-in belongs to the operator. It cannot identify an attendee's device.
func pairActions(rows []readdetail.Action, entries []*user.AdminActivityEntry) []actionDetail {
	result := make([]actionDetail, len(rows))
	positions := make(map[string]int)
	for i, row := range rows {
		result[i].Visit = row.Visit
		if row.Reference == "" {
			continue
		}
		if _, seen := positions[row.Reference]; seen {
			positions[row.Reference] = -1
		} else {
			positions[row.Reference] = i
		}
	}
	for i, e := range entries {
		ref := e.Item
		switch e.Kind {
		case "discussion_reply":
			ref = e.ReplyRef
		case "article_post", "discussion_post", "event_created", "group_created":
		default:
			continue
		}
		if p, ok := positions[e.Kind+":"+ref]; ref != "" && ok && p >= 0 && rows[p].At.In(analytics.ActivityZone).Format(time.DateOnly) == e.Day {
			result[p].Entry = &i
		}
	}
	return result
}
