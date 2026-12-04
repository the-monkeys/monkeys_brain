package moderation

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/searchcrawler"
)

const publicBlogCatalogPath = "/api/v2/blog/public-catalog"
const PublicCatalogFilterKey = "moderation.public_catalog_filter"
const publicCatalogFilteredKey = "moderation.public_catalog_filtered"

type PublicCatalogFilter func([]map[string]any, bool) ([]map[string]any, []publiccatalog.Location, error)

var catalogPrefix = regexp.MustCompile(`^[\p{L}\p{N}\p{M}_-]+$`)
var catalogReadable = regexp.MustCompile(`[\p{L}\p{N}]`)

// Locations carry only an already-public URL and dates. Never synthesize a
// restricted title, preview, tag, body or thumbnail from source content.
func restrictedCatalogPath(row map[string]any, id string) string {
	suffix := "-" + id
	for _, field := range []string{"canonical_slug", "slug"} {
		stored, _ := row[field].(string)
		if stored == "" || len(stored) > 2048 {
			continue
		}
		decoded, err := url.PathUnescape(stored)
		if err != nil || !catalogPrefix.MatchString(decoded) {
			continue
		}
		prefix := decoded
		if strings.HasSuffix(decoded, suffix) {
			prefix = strings.TrimSuffix(decoded, suffix)
		} else if field == "canonical_slug" {
			continue
		}
		if prefix != "" && catalogReadable.MatchString(prefix) {
			return "/blog/" + url.PathEscape(prefix) + suffix
		}
	}
	return "/blog/post" + suffix
}

func (s *Service) publicCatalogFilter(c *gin.Context) PublicCatalogFilter {
	return func(rows []map[string]any, includeRestricted bool) ([]map[string]any, []publiccatalog.Location, error) {
		if err := c.Request.Context().Err(); err != nil {
			return nil, nil, err
		}
		safe := []map[string]any{}
		locations := []publiccatalog.Location{}
		if len(rows) > publiccatalog.PageSize {
			return nil, nil, fmt.Errorf("catalog admission bound exceeded")
		}
		targets := make([]*pb.Target, len(rows))
		seen := map[string]bool{}
		for i, row := range rows {
			id, _ := row["blog_id"].(string)
			if !publiccatalog.ValidID(id) || seen[id] {
				return nil, nil, fmt.Errorf("invalid catalog identity")
			}
			seen[id] = true
			targets[i] = &pb.Target{Kind: "blog", Id: id}
		}
		if len(rows) > 0 {
			result, err := s.check(c, targets, true)
			if err != nil {
				return nil, nil, err
			}
			for i, access := range result.Items {
				row := rows[i]
				if access.Revealed || access.CanReveal {
					return nil, nil, fmt.Errorf("invalid anonymous catalog policy")
				}
				if access.Reason == "not_found" || access.Revision < 1 || access.ScanStatus == "" || !publiccatalog.EligibleSource(row) {
					continue
				}
				if access.IsNsfw {
					if includeRestricted && s.crawler != nil && s.crawler.Enabled() && searchcrawler.SupportsBlogID(targets[i].Id) && indexableBlog(row, access) {
						id := targets[i].Id
						published, _ := row["published_time"].(string)
						location := publiccatalog.Location{Path: restrictedCatalogPath(row, id), PublishedTime: published}
						if modified, ok := row["content_modified_at"].(string); ok {
							if _, err := time.Parse(time.RFC3339Nano, modified); err == nil {
								location.ContentModifiedAt = modified
							}
						}
						locations = append(locations, location)
					}
					continue
				}
				if access.Reason != "" {
					continue
				}
				title, _ := row["title"].(string)
				if strings.TrimSpace(title) == "" {
					continue
				}
				projected := map[string]any{}
				for _, field := range []string{"blog_id", "title", "first_image", "first_paragraph", "owner_account_id", "published_time", "tags", "canonical_slug", "content_modified_at", "topic_senses", "seo_description", "rss_guid", "content_type"} {
					if value, present := row[field]; present {
						projected[field] = value
					}
				}
				projected["audience"] = "public"
				applyRating(projected, access)
				safe = append(safe, projected)
			}
		}
		if err := c.Request.Context().Err(); err != nil {
			return nil, nil, err
		}
		c.Set(publicCatalogFilteredKey, true)
		return safe, locations, nil
	}
}
