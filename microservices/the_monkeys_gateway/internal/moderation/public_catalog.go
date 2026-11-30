package moderation

import (
	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"regexp"
)

const publicDiscussionCatalogPath = "/api/v1/discussions/public-catalog"

var publicDiscussionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// The service already filters candidates with the shared moderation store. Check
// again at the HTTP boundary, always anonymously, before exporting any IDs.
func (s *Service) publicDiscussionCatalog(c *gin.Context, root any) bool {
	obj, ok := root.(map[string]any)
	if !ok {
		return false
	}
	for key := range obj {
		if key != "discussion_ids" && key != "next_cursor" {
			return false
		}
	}
	rows, ok := obj["discussion_ids"].([]any)
	if !ok || len(rows) > 1000 {
		return false
	}
	targets := make([]*pb.Target, 0, len(rows))
	seen := map[string]bool{}
	for _, v := range rows {
		id, ok := v.(string)
		if !ok || !publicDiscussionID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
		targets = append(targets, &pb.Target{Kind: "discussion", Id: id})
	}
	if value, exists := obj["next_cursor"]; exists {
		next, ok := value.(string)
		if !ok || len(targets) != 1000 || next != targets[len(targets)-1].Id {
			return false
		}
	}
	if len(targets) == 0 {
		return true
	}
	res, err := s.check(c, targets, true)
	if err != nil {
		return false
	}
	for _, a := range res.Items {
		if a.IsNsfw || a.Reason != "" || a.Revision < 1 || a.ScanStatus == "" || a.Revealed || a.CanReveal {
			return false
		}
	}
	return true
}
