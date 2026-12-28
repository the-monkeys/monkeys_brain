package admin

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"google.golang.org/protobuf/types/known/structpb"
)

func (asc *AdminServiceClient) ArticleOpens(c *gin.Context) { asc.contentOpens(c, analytics.Article) }
func (asc *AdminServiceClient) contentOpens(c *gin.Context, scope analytics.ReadScope) {
	c.Header("Cache-Control", "private, no-store")
	q := c.Request.URL.Query()
	idFilter := q.Get(scope.ID())
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if len(q[scope.ID()]) != 1 || (q.Has("article_id") && q.Has("discussion_id")) || len(q["offset"]) > 1 || !staffArticleID.MatchString(idFilter) || err != nil || offset < 0 || offset > 9975 || offset%25 != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose content and a valid page."})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Read details unavailable"}) }
	if asc.Activity == nil {
		unavailable()
		return
	}
	resp, err := asc.Activity.GetContentAnalytics(ctx, &pb.GetContentAnalyticsRequest{ContentType: "staff_" + scope.Name + "_opens", ContentId: idFilter, TimeRange: "24h", Offset: int32(offset)})
	fields := resp.GetAnalyticsSummary().GetFields()
	list := fields["rows"].GetListValue()
	if err != nil || resp.GetStatusCode() != 200 || resp.GetError() != nil || fields[scope.ID()].GetStringValue() != idFilter || list == nil || len(list.Values) > 25 {
		unavailable()
		return
	}
	ids := make([]string, len(list.Values))
	for i, row := range list.Values {
		id := row.GetStructValue().GetFields()["session"].GetStringValue()
		if !strings.HasPrefix(id, scope.Prefix) || len(id) > 96 {
			unavailable()
			return
		}
		ids[i] = id
	}
	var addresses []any
	if len(ids) > 0 {
		addresses, err = asc.ReadDetails.Lookup(ctx, ids)
		if err != nil || len(addresses) != len(ids) {
			unavailable()
			return
		}
	}
	rows := make([]gin.H, len(ids))
	for i, row := range list.Values {
		addr, _ := addresses[i].(string)
		rows[i] = visibleOpen(row.GetStructValue().Fields, addr)
	}
	asc.logger.Infow("staff viewed read diagnostics", "actor", c.GetString("accountId"), scope.Name, idFilter, "rows", len(rows))
	c.JSON(http.StatusOK, gin.H{"rows": rows, "more": fields["more"].GetBoolValue()})
}

func visibleOpen(fields map[string]*structpb.Value, raw string) gin.H {
	text := func(k string) string { return fields[k].GetStringValue() }
	row := gin.H{"at": text("at"), "signed": fields["signed"].GetBoolValue()}
	ip, err := netip.ParseAddr(raw)
	if err != nil || ip.Zone() != "" {
		return row
	}
	scope, prefix := analytics.Network(raw)
	row["ip"], row["scope"] = ip.String(), scope
	row["device"], row["os"], row["browser"] = text("device"), text("os"), text("browser")
	row["source"] = analytics.TrafficSource(text("source"))
	if scope == "public" && prefix == text("network") {
		row["country"], row["city"] = text("country"), text("city")
	}
	return row
}
