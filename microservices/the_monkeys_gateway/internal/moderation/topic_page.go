package moderation

import (
	"errors"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
)

const publicTopicPagePath = "/api/v2/blog/topic-feed"
const TopicPageFilterKey = "moderation.topic_page_filter"
const topicPageFilteredKey = "moderation.topic_page_filtered"

// TopicPageFilter admits only anonymously public content before the handler
// derives a label or continuation from it. It reuses the middleware's client.
type TopicPageFilter func([]map[string]any) ([]map[string]any, error)

func (s *Service) topicPageFilter(c *gin.Context) TopicPageFilter {
	return func(rows []map[string]any) ([]map[string]any, error) {
		if len(rows) > topicfeed.PageSize {
			return nil, errors.New("invalid topic page")
		}
		targets := make([]*pb.Target, len(rows))
		seen := map[string]bool{}
		for i, row := range rows {
			id, _ := row["blog_id"].(string)
			if id == "" || seen[id] {
				return nil, errors.New("invalid topic identity")
			}
			seen[id] = true
			targets[i] = &pb.Target{Kind: "blog", Id: id}
		}
		approved := make([]map[string]any, 0, len(rows))
		if len(rows) != 0 {
			res, err := s.check(c, targets, true)
			if err != nil {
				return nil, err
			}
			for i, a := range res.Items {
				if a.IsNsfw || a.Reason != "" || a.Revision < 1 || a.ScanStatus == "" || a.Revealed || a.CanReveal {
					continue
				}
				applyRating(rows[i], a)
				approved = append(approved, rows[i])
			}
		}
		c.Set(topicPageFilteredKey, true)
		return approved, nil
	}
}
