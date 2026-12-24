package blog

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// This endpoint consumes a public projection only. Never substitute inbox records.
type headline struct {
	Title       string     `json:"headline"`
	Publisher   string     `json:"source_name"`
	URL         string     `json:"source_url"`
	Published   time.Time  `json:"source_published_at"`
	ID          string     `json:"story_id,omitempty"`
	Category    string     `json:"category,omitempty"`
	Author      string     `json:"source_author,omitempty"`
	Status      string     `json:"review_status,omitempty"`
	Reviewed    *time.Time `json:"reviewed_at,omitempty"`
	Substantive bool       `json:"is_substantive,omitempty"`
	Intro       string     `json:"intro,omitempty"`
	Paragraphs  []string   `json:"paragraphs,omitempty"`
	Image       string     `json:"image_url,omitempty"`
	Credit      string     `json:"image_credit,omitempty"`
}

type headlineFeed struct {
	endpoint string
	mu       sync.Mutex
	next     time.Time
	items    []headline
}

const headlineLifetime = 7 * 24 * time.Hour

func (h headline) card() headline {
	h.Paragraphs = nil
	return h
}

// Resolve only from the same public snapshot as the listing. User-provided
// URLs, inbox rows and publisher pages are never requested by the reader.
func (f *headlineFeed) story(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	items := f.latest()
	cutoff := time.Now().Add(-headlineLifetime)
	for _, item := range items {
		if item.ID != c.Param("id") || !item.Published.After(cutoff) {
			continue
		}
		related := make([]headline, 0, 4)
		for _, other := range items {
			if other.ID != item.ID && other.Category == item.Category && other.Published.After(cutoff) {
				related = append(related, other.card())
				if len(related) == 4 {
					break
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"story": item, "related": related})
		return
	}
	c.Status(http.StatusNotFound)
}

func (f *headlineFeed) serve(c *gin.Context) {
	items := f.latest()
	limit, err := strconv.Atoi(c.Query("limit"))
	if err != nil || limit < 1 || limit > len(items) {
		limit = len(items)
	}
	query := strings.ToLower(strings.TrimSpace(c.Query("q")))
	publisher := c.Query("publisher")
	category := c.Query("category")
	indexOnly := c.Query("index") == "1"
	publishers := make(map[string]int)
	categories := make(map[string]int)
	// The public projection expires seven days after source publication,
	// including during an outage. Do not mutate the shared cached slice.
	cutoff := time.Now().Add(-headlineLifetime)
	visible := make([]headline, 0, limit)
	total := 0
	for _, item := range items {
		if !item.Published.After(cutoff) || (indexOnly && !item.Substantive) || (query != "" && !strings.Contains(strings.ToLower(item.Title+" "+item.Publisher+" "+item.Category+" "+item.Author), query)) {
			continue
		}
		if item.Category != "" {
			categories[item.Category]++
		}
		if category != "" && item.Category != category {
			continue
		}
		publishers[item.Publisher]++
		if publisher != "" && item.Publisher != publisher {
			continue
		}
		total++
		if len(visible) < limit {
			visible = append(visible, item.card())
		}
	}
	// Revalidate the exact visible window, including edits at the same URL.
	body, _ := json.Marshal(struct {
		Headlines  []headline     `json:"headlines"`
		Total      int            `json:"total,omitempty"`
		Publishers map[string]int `json:"publishers,omitempty"`
		Categories map[string]int `json:"categories,omitempty"`
	}{visible, total, publishers, categories})
	tag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))
	c.Header("Cache-Control", "private, no-cache, must-revalidate")
	c.Header("ETag", tag)
	if c.GetHeader("If-None-Match") == tag {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

func (f *headlineFeed) latest() []headline {
	// Coalesce concurrent requests. A transient outage keeps only the last
	// cleared batch in memory. Empty results and lost access clear it.
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.items == nil {
		f.items = []headline{}
	}
	if f.endpoint == "" || time.Now().Before(f.next) {
		return f.items
	}
	f.next = time.Now().Add(4 * time.Second)
	client := http.Client{
		Timeout:       2500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Get(f.endpoint)
	if err != nil {
		return f.items
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return f.items
	}
	if res.StatusCode != http.StatusOK {
		f.items = []headline{}
		return f.items
	}
	var page struct {
		Headlines []headline `json:"headlines"`
	}
	// Bound the complete seven-day public snapshot by bytes, not article count.
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, &page) != nil || page.Headlines == nil {
		return f.items
	}
	seen := map[string]bool{}
	f.items = make([]headline, 0, len(page.Headlines))
	for _, item := range page.Headlines {
		u, err := url.Parse(item.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			seen[item.URL] || item.Published.IsZero() || item.Published.After(time.Now()) ||
			strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Publisher) == "" {
			continue
		}
		seen[item.URL] = true
		hash := sha256.Sum256([]byte(item.URL))
		item.ID = fmt.Sprintf("%x", hash[:12])
		item.Intro = ""
		if item.Substantive && item.Status == "editorial_brief" && item.Reviewed != nil && len(item.Paragraphs) > 1 && strings.TrimSpace(item.Paragraphs[0]) != "" {
			item.Intro = item.Paragraphs[0]
		} else {
			item.Paragraphs, item.Reviewed, item.Substantive, item.Status = nil, nil, false, "headline_only"
		}
		if img, err := url.Parse(item.Image); err != nil || img.Scheme != "https" || img.Hostname() == "" || img.User != nil || strings.TrimSpace(item.Credit) == "" {
			item.Image, item.Credit = "", ""
		}
		f.items = append(f.items, item)
	}
	return f.items
}
