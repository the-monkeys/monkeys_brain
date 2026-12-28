package activity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/readdetail"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
)

// The receipt limits attribution to a recent authorized lookup. It cannot
// establish that a human read the material and must not authorize a prize.
const readWindow = 30 * time.Minute

type Recorder struct {
	Config      *config.Config
	ReadDetails *readdetail.Store
	Scope       analytics.ReadScope
}

func (asc Recorder) readMAC(parts ...string) string {
	mac := hmac.New(sha256.New, []byte(asc.Config.JWT.SecretKey))
	mac.Write([]byte("monkeys/" + asc.Scope.Name + "/v1"))
	for _, p := range parts {
		fmt.Fprintf(mac, "%d:%s", len(p), p)
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

func (asc Recorder) Issue(ctx *gin.Context, id string, now time.Time) string {
	if asc.Config == nil || asc.Config.JWT.SecretKey == "" || id == "" {
		return ""
	}
	account := ctx.GetString("accountId")
	stamp := strconv.FormatInt(now.UnixMilli(), 10)
	// A discussion page is rendered on the server. Sign the authorized lookup
	// only. The browser supplies its visitor key after the content gate opens.
	if asc.Scope == analytics.Discussion {
		return stamp + ".thread." + asc.readMAC("open", id, account, stamp, "thread")
	}
	info := utils.GetClientInfo(ctx)
	visitor := info.VisitorID
	if len(visitor) < 8 || len(visitor) > 128 || info.SessionID == "" || !info.AllowsRead() {
		return ""
	}
	if account != "" {
		visitor = account
	}
	// Rotate pseudonyms. Do not put account IDs or raw visitor keys in receipts.
	alias := asc.readMAC("visitor", now.UTC().Format("2006-01"), account, visitor)
	return stamp + "." + alias + "." + asc.readMAC("open", id, account, stamp, alias)
}

type Reading struct {
	ReadDetails bool   `json:"read_details"`
	Source      string `json:"source"`
	Diagnostics bool   `json:"diagnostics"`
	Receipt     string `json:"read_receipt"`
	Type        string `json:"interaction_type"`
	Duration    int64  `json:"duration_ms"`
}

func (asc Recorder) Verify(ctx *gin.Context, id string, input Reading, now time.Time) (*pb.TrackInteractionReq, bool) {
	info := utils.GetClientInfo(ctx)
	if len(input.Receipt) > 96 || asc.Config == nil || asc.Config.JWT.SecretKey == "" || !info.AllowsRead() {
		return nil, false
	}
	parts := strings.Split(input.Receipt, ".")
	if len(parts) != 3 {
		return nil, false
	}
	account := ctx.GetString("accountId")
	stamp, alias := parts[0], parts[1]
	expected := asc.readMAC("open", id, account, stamp, alias)
	if !hmac.Equal([]byte(parts[2]), []byte(expected)) {
		return nil, false
	}
	ms, err := strconv.ParseInt(stamp, 10, 64)
	start := time.UnixMilli(ms)
	elapsed := now.Sub(start)
	if err != nil || elapsed < time.Second || elapsed > readWindow+time.Minute {
		return nil, false
	}
	if asc.Scope == analytics.Discussion {
		visitor := info.VisitorID
		if alias != "thread" || len(visitor) < 8 || len(visitor) > 128 || info.SessionID == "" {
			return nil, false
		}
		if account != "" {
			visitor = account
		}
		alias = asc.readMAC("visitor", start.UTC().Format("2006-01"), account, visitor)
	}
	action := asc.Scope.Open
	switch input.Type {
	case asc.Scope.Name + "_open":
		if input.Duration != 0 {
			return nil, false
		}
	case "read_duration":
		action = asc.Scope.Duration
		if input.Duration < 1000 || input.Duration > readWindow.Milliseconds() || input.Duration > elapsed.Milliseconds()+1000 {
			return nil, false
		}
	default:
		return nil, false
	}

	// The same item and reader share one ID within a fixed half hour,
	// including requests retried by the queue or sent from parallel tabs.
	window := start.UTC().Truncate(readWindow).Format("200601021504")
	diagnostics := input.Diagnostics && action == asc.Scope.Open
	if diagnostics {
		info.IPAddress = asc.ReadDetails.Address(ctx.Request).String()
	}
	client := info.Article(diagnostics)
	if diagnostics {
		client.UtmSource = analytics.TrafficSource(input.Source)
	}
	client.SessionId = asc.Scope.Prefix + window + "-" + asc.readMAC("session", window, id, alias)
	client.VisitorId = alias
	return &pb.TrackInteractionReq{BlogId: id, AccountId: account, InteractionType: action, DurationMs: input.Duration, ClientInfo: client}, true
}
