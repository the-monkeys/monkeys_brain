package blog

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
)

// The receipt limits attribution to a recent authorized lookup. It cannot
// establish that a human read the material and must not authorize a prize.
const readWindow = 30 * time.Minute

func (asc *BlogServiceClient) readMAC(parts ...string) string {
	mac := hmac.New(sha256.New, []byte(asc.config.JWT.SecretKey))
	mac.Write([]byte("monkeys/article/v1"))
	for _, p := range parts {
		fmt.Fprintf(mac, "%d:%s", len(p), p)
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

func (asc *BlogServiceClient) issueRead(ctx *gin.Context, id string, now time.Time) string {
	info := utils.GetClientInfo(ctx)
	visitor := info.VisitorID
	if len(visitor) < 8 || len(visitor) > 128 || info.SessionID == "" || asc.config == nil || asc.config.JWT.SecretKey == "" || !info.AllowsRead() {
		return ""
	}
	account := ctx.GetString("accountId")
	if account != "" {
		visitor = account
	}
	// Rotate pseudonyms. Do not put account IDs or raw visitor keys in receipts.
	alias := asc.readMAC("visitor", now.UTC().Format("2006-01"), account, visitor)
	stamp := strconv.FormatInt(now.UnixMilli(), 10)
	return stamp + "." + alias + "." + asc.readMAC("open", id, account, stamp, alias)
}

type reading struct {
	ReadDetails bool   `json:"read_details"`
	Source      string `json:"source"`
	Diagnostics bool   `json:"diagnostics"`
	Receipt     string `json:"read_receipt"`
	Type        string `json:"interaction_type"`
	Duration    int64  `json:"duration_ms"`
}

func (asc *BlogServiceClient) validateRead(ctx *gin.Context, id string, input reading, now time.Time) (*pb.TrackInteractionReq, bool) {
	info := utils.GetClientInfo(ctx)
	if len(input.Receipt) > 96 || asc.config == nil || asc.config.JWT.SecretKey == "" || !info.AllowsRead() {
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
	action := constants.READ_BLOG
	switch input.Type {
	case "article_open":
		if input.Duration != 0 {
			return nil, false
		}
	case "read_duration":
		action = "read_duration"
		if input.Duration < 1000 || input.Duration > readWindow.Milliseconds() || input.Duration > elapsed.Milliseconds()+1000 {
			return nil, false
		}
	default:
		return nil, false
	}

	// The same article and reader share one ID within a fixed half hour,
	// including requests retried by the queue or sent from parallel tabs.
	window := start.UTC().Truncate(readWindow).Format("200601021504")
	diagnostics := input.Diagnostics && action == constants.READ_BLOG
	if diagnostics {
		info.IPAddress = asc.ReadDetails.Address(ctx.Request).String()
	}
	client := info.Article(diagnostics)
	if diagnostics {
		client.UtmSource = analytics.TrafficSource(input.Source)
	}
	client.SessionId = "r1-" + window + "-" + asc.readMAC("session", window, id, alias)
	client.VisitorId = alias
	return &pb.TrackInteractionReq{BlogId: id, AccountId: account, InteractionType: action, DurationMs: input.Duration, ClientInfo: client}, true
}

func (asc *BlogServiceClient) TrackBlogActivity(ctx *gin.Context) {
	id := ctx.Param("blog_id")
	var input reading
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 1024)
	if id == "" || ctx.ShouldBindJSON(&input) != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid activity"})
		return
	}
	// Old clients do not carry proof of an open. Do not accept their
	// self-reported times as validated reads or fail their page unloads.
	if input.Receipt == "" && (input.Type == "read_duration" || input.Type == "interaction" || input.Type == "") {
		ctx.JSON(http.StatusOK, gin.H{"success": false, "message": "unverified activity ignored"})
		return
	}
	req, ok := asc.validateRead(ctx, id, input, time.Now())
	if !ok {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid activity"})
		return
	}
	// Visibility and group membership can change after issuing the receipt.
	if !asc.acl().RequireCanViewPublished(ctx, id) {
		return
	}
	resp, err := asc.Client.TrackInteraction(ctx.Request.Context(), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "failed to track interaction"})
		return
	}
	if resp.Success && input.ReadDetails && input.Diagnostics && input.Type == "article_open" && ctx.GetHeader("Sec-GPC") != "1" {
		if err := asc.ReadDetails.Record(ctx.Request, req.ClientInfo.SessionId); err != nil {
			asc.log.Warn("optional article diagnostics cache unavailable")
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"success": resp.Success, "message": resp.Message})
}
