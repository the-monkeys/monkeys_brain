package readdetail

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
)

// Key only to the signed-in actor. Never record request bodies, raw URLs,
// poll answers, a host's attendee ID, files, or the contents of private posts.
type Visit struct {
	Reported bool      `json:"reported,omitempty"`
	At       time.Time `json:"at"`
	Action   string    `json:"action"`
	IP       string    `json:"ip"`
	Scope    string    `json:"scope"`
	Device   string    `json:"device"`
	OS       string    `json:"os"`
	Browser  string    `json:"browser"`
	Source   string    `json:"source"`
	City     string    `json:"city,omitempty"`
	Country  string    `json:"country,omitempty"`
}
type Action struct {
	Visit
	Reference string
}

const actionKey = "staff.action"
const maxActions = 100

// Generated identifiers come from successful RPCs, never the request body.
func Created(c *gin.Context, action, reference string) {
	c.Set(actionKey, Action{Visit: Visit{Action: action}, Reference: reference})
}

var writes = map[string]string{
	"POST /api/v1/discussions/:id/hide":                   "Hid discussion",
	"PATCH /api/v1/user/cards/:card_id":                   "Updated business card",
	"POST /api/v1/user/invite/:blog_id/":                  "Invited co-author",
	"POST /api/v1/user/revoke-invite/:blog_id/":           "Revoked co-author invitation",
	"POST /api/v1/user/topics":                            "Created topic",
	"POST /api/v1/events/:slug/tiers":                     "Created ticket tier",
	"PUT /api/v1/events/:slug/tiers/:id":                  "Updated ticket tier",
	"DELETE /api/v1/events/:slug/tiers/:id":               "Removed ticket tier",
	"POST /api/v1/events/:slug/coupons":                   "Created event coupon",
	"DELETE /api/v1/events/:slug/coupons/:id":             "Deleted event coupon",
	"POST /api/v1/events/:slug/attendees/:id/review":      "Reviewed event attendee",
	"DELETE /api/v1/events/:slug/comments/:id":            "Deleted event comment",
	"DELETE /api/v1/events/:slug/react":                   "Removed event reaction",
	"POST /api/v1/events/:slug/cohosts":                   "Added event co-host",
	"DELETE /api/v1/events/:slug/cohosts/:username":       "Removed event co-host",
	"POST /api/v1/events/:slug/images/cover":              "Uploaded event cover",
	"DELETE /api/v1/events/:slug/images/cover":            "Deleted event cover",
	"POST /api/v1/events/:slug/photos":                    "Added event photo",
	"DELETE /api/v1/events/:slug/photos/:photo":           "Removed event photo",
	"PUT /api/v1/groups/:slug/members/:username/role":     "Changed group role",
	"DELETE /api/v1/groups/:slug/members/:username":       "Removed group member",
	"POST /api/v1/groups/:slug/members/:username/ban":     "Banned group member",
	"POST /api/v1/groups/:slug/members/:username/approve": "Approved group membership",
	"POST /api/v1/groups/:slug/members/:username/reject":  "Declined group membership",
	"POST /api/v1/groups/:slug/members":                   "Added group member",
	"POST /api/v1/groups/:slug/invites":                   "Created group invitation",
	"DELETE /api/v1/groups/:slug/invites/:id":             "Revoked group invitation",
	"POST /api/v1/group-invites/:token/accept":            "Accepted group invitation",
	"POST /api/v1/groups/:slug/images/:kind":              "Uploaded group image",
	"DELETE /api/v1/groups/:slug/images/:kind":            "Removed group image",
	"POST /api/v1/groups/:slug/rules":                     "Added group rule",
	"PUT /api/v1/groups/:slug/rules/:id":                  "Changed group rule",
	"DELETE /api/v1/groups/:slug/rules/:id":               "Deleted group rule",
	"POST /api/v2/storage/posts/:id":                      "Uploaded post file",
	"PUT /api/v2/storage/posts/:id/:fileName":             "Updated post file",
	"DELETE /api/v2/storage/posts/:id/:fileName":          "Deleted post file",
	"POST /api/v1/blog/publish/:blog_id":                  "Published article",
	"POST /api/v1/blog/archive/:blog_id":                  "Archived article",
	"DELETE /api/v1/blog/:blog_id":                        "Deleted article",
	"POST /api/v2/blog/:blog_id/schedule_blog":            "Scheduled article",
	"POST /api/v2/blog/to-draft/:blog_id":                 "Moved article to drafts",
	"POST /api/v1/user/like/:blog_id":                     "Liked article",
	"POST /api/v1/user/unlike/:blog_id":                   "Removed article like",
	"POST /api/v1/user/bookmark/:blog_id":                 "Saved article",
	"POST /api/v1/user/remove-bookmark/:blog_id":          "Removed article bookmark",
	"POST /api/v1/user/follow/:username":                  "Followed member",
	"POST /api/v1/user/unfollow/:username":                "Unfollowed member",
	"PUT /api/v1/user/follow-topics/:user_name":           "Followed topics",
	"PUT /api/v1/user/un-follow-topics/:user_name":        "Unfollowed topics",
	"POST /api/v1/user/cards":                             "Created business card",
	"PUT /api/v1/user/cards/:card_id":                     "Updated business card",
	"DELETE /api/v1/user/cards/:card_id":                  "Deleted business card",
	"POST /api/v1/discussions/:id/like":                   "Changed discussion like",
	"POST /api/v1/discussions/:id/vote":                   "Voted in poll",
	"PUT /api/v1/discussions/:id":                         "Edited discussion",
	"DELETE /api/v1/discussions/:id":                      "Deleted discussion",
	"POST /api/v1/events/:slug/rsvp":                      "Submitted RSVP",
	"DELETE /api/v1/events/:slug/rsvp":                    "Cancelled RSVP",
	"POST /api/v1/events/:slug/save":                      "Saved event",
	"DELETE /api/v1/events/:slug/save":                    "Removed saved event",
	"POST /api/v1/events/:slug/publish":                   "Published event",
	"POST /api/v1/events/:slug/cancel":                    "Cancelled event",
	"POST /api/v1/events/:slug/comments":                  "Commented on event",
	"POST /api/v1/events/:slug/react":                     "Reacted to event",
	"PUT /api/v1/events/:slug":                            "Updated event",
	"PUT /api/v1/events/:slug/attendees/:id/attendance":   "Updated attendance as host",
	"DELETE /api/v1/events/:slug":                         "Deleted event",
	"POST /api/v1/groups/:slug/publish":                   "Published group",
	"POST /api/v1/groups/:slug/join":                      "Requested group membership",
	"DELETE /api/v1/groups/:slug/membership":              "Left group",
	"PUT /api/v1/groups/:slug":                            "Updated group",
	"DELETE /api/v1/groups/:slug":                         "Deleted group",
}

// Only these browser-only actions can be reported by a client. None can
// produce a reward, a read receipt, or a server-verified activity.
var clientActions = map[string]string{
	"studio": "Opened Studio", "magazine-cover": "Opened Magazine Cover", "snapshot": "Opened Snapshot", "cards": "Opened Business Cards",
	"cover_download": "Downloaded cover", "cover_copy": "Copied cover", "cover_share": "Shared cover",
	"snapshot_copy": "Copied snapshot", "card_copy": "Copied business card",
	"snapshot_download": "Downloaded snapshot", "card_download": "Downloaded business card",
	"event": "Opened event", "group": "Opened group",
}

func BrowserAction(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if label := clientActions[c.Param("action")]; label != "" {
		Created(c, label, "")
	} else {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	c.Status(http.StatusNoContent)
}

func actionFrom(c *gin.Context, s *Store) (Action, bool) {
	var a Action
	if c.IsAborted() || c.Writer.Status()/100 != 2 || c.Writer.Header().Get("Idempotency-Replayed") == "true" || c.GetString("accountId") == "" ||
		c.GetHeader("Sec-GPC") == "1" || c.GetHeader("Sec-Fetch-Site") == "cross-site" {
		return a, false
	}
	source, ok := strings.CutPrefix(c.GetHeader("X-Monkeys-Activity-Details"), "v1:")
	if !ok || analytics.TrafficSource(source) == "" {
		return a, false
	}
	if v, ok := c.Get(actionKey); ok {
		a = v.(Action)
		a.Reported = c.FullPath() == "/api/v2/activity/actions/:action"
	} else {
		a.Action = writes[c.Request.Method+" "+c.FullPath()]
		if a.Action == "Published article" {
			a.Reference = "article_post:" + c.Param("blog_id")
		}
	}
	if a.Action == "" || !utils.GetClientInfo(c).AllowsRead() {
		return a, false
	}
	ip := s.Address(c.Request)
	if !ip.IsValid() {
		return a, false
	}
	a.At = time.Now().UTC()
	a.Source, a.IP = source, ip.String()
	a.Scope, _ = analytics.Network(a.IP)
	a.Device, a.OS, a.Browser = analytics.Device(c.Request.UserAgent())
	return a, true
}

// One short, optional write per shared action. Only random IDs live in
// the index. Each diagnostic expires independently even during heavy use.
var saveAction = redis.NewScript(`
redis.call('SET', KEYS[2], ARGV[1], 'EX', 86400)
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[3])
local evicted = redis.call('ZRANGE', KEYS[1], 0, -tonumber(ARGV[4])-1)
for _, id in ipairs(evicted) do
 redis.call('DEL', KEYS[1] .. ':' .. id)
 redis.call('ZREM', KEYS[1], id)
end
redis.call('EXPIRE', KEYS[1], 86400)
return 1
`)

func (s *Store) Observe(c *gin.Context) {
	c.Next()
	if s == nil || s.cache == nil || c.GetHeader("X-Monkeys-Activity-Details") == "" {
		return
	}
	a, ok := actionFrom(c, s)
	if !ok {
		return
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 150*time.Millisecond)
	defer cancel()
	index := "staff:actions:" + c.GetString("accountId")
	id := rand.Text()
	_, _ = saveAction.Run(ctx, s.cache, []string{index, index + ":" + id}, raw, a.At.UnixMicro(), id, maxActions).Result()
}

func (s *Store) Recent(ctx context.Context, account string) ([]Action, error) {
	if s == nil || s.cache == nil || account == "" {
		return nil, redis.Nil
	}
	index := "staff:actions:" + account
	ids, err := s.cache.ZRevRange(ctx, index, 0, maxActions-1).Result()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	for i, id := range ids {
		ids[i] = index + ":" + id
	}
	data, err := s.cache.MGet(ctx, ids...).Result()
	if err != nil {
		return nil, err
	}
	var result []Action
	for _, v := range data {
		var a Action
		if raw, ok := v.(string); ok && json.Unmarshal([]byte(raw), &a) == nil && time.Since(a.At) < 24*time.Hour {
			result = append(result, a)
		}
	}
	return result, nil
}
