package admin

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"google.golang.org/protobuf/types/known/structpb"
)

type readerName struct {
	ID       string `json:"account_id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (asc *AdminServiceClient) SearchReaders(c *gin.Context) {
	q := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Query("q")), "@"))
	if q == "" || len(q) > 128 || strings.ContainsAny(q, "%\\") || strings.Trim(q, "_") == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Enter a name or username."})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	stream, err := asc.Client.SearchUser(ctx)
	if err == nil {
		err = stream.Send(&user.UserDetailReq{SearchTerm: q, Limit: 10})
	}
	if err == nil {
		err = stream.CloseSend()
	}
	matches := make([]readerName, 0, 10)
	for err == nil && len(matches) < 10 {
		var resp *user.FollowerFollowingResp
		resp, err = stream.Recv()
		for _, u := range resp.GetUsers() {
			matches = append(matches, readerName{u.AccountId, u.Username, strings.TrimSpace(u.FirstName + " " + u.LastName)})
		}
	}
	if err != nil && err != io.EOF {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Reader search unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": matches})
}

// Resolve names in one batch, in activity order. Do not return the profile,
// raw events, visitor identifiers, or rows for accounts that no longer exist.
func (asc *AdminServiceClient) writeReaders(ctx context.Context, c *gin.Context, account string, report *structpb.Struct) {
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Reader report unavailable"}) }
	list := report.Fields["readers"].GetListValue()
	if list == nil || len(list.Values) > 10 || report.Fields["account_id"].GetStringValue() != account {
		unavailable()
		return
	}
	ids := make([]string, 0, len(list.Values))
	for _, row := range list.Values {
		id := row.GetStructValue().GetFields()["account_id"].GetStringValue()
		if id == "" || account != "" && id != account {
			unavailable()
			return
		}
		ids = append(ids, id)
	}
	names := map[string]readerName{}
	if len(ids) > 0 {
		profiles, err := asc.Client.GetBatchUserDetails(ctx, &user.GetBatchUserDetailsReq{AccountIds: ids})
		if err != nil {
			unavailable()
			return
		}
		for _, u := range profiles.GetUsers() {
			if u.AccountId == "" {
				unavailable()
				return
			}
			names[u.AccountId] = readerName{u.AccountId, u.Username, strings.TrimSpace(u.FirstName + " " + u.LastName)}
		}
	}
	rows := make([]gin.H, 0, len(ids))
	for i, id := range ids {
		if person, ok := names[id]; ok {
			fields := list.Values[i].GetStructValue().Fields
			rows = append(rows, gin.H{"user": person, "opens": fields["opens"].GetNumberValue(), "timed": fields["timed"].GetNumberValue(),
				"engaged": fields["engaged"].GetNumberValue(), "total_ms": fields["total_ms"].GetNumberValue()})
		}
	}
	c.JSON(http.StatusOK, gin.H{"readers": rows})
}
