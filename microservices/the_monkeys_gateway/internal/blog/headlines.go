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
	endpoint   string
	mu         sync.Mutex
	next       time.Time
	refreshing bool
	items      []headline
}

const headlineLifetime = 7 * 24 * time.Hour
const refreshInterval = 4 * time.Second

func (h headline) card() headline {
	h.Paragraphs = nil
	return h
}

// Resolve only from the same public snapshot as the listing. User-provided
// URLs, inbox rows and publisher pages are never requested by the reader.
func (f *headlineFeed) story(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	items := f.snapshot(c)
	if items == nil {
		return
	}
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
	items := f.snapshot(c)
	if items == nil {
		return
	}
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

func (f *headlineFeed) snapshot(c *gin.Context) []headline {
	if f.endpoint == "" {
		return []headline{}
	}
	items := f.latest()
	if items == nil {
		// No successful read yet. A temporary outage cannot confirm a removal.
		c.Header("Cache-Control", "no-store")
		c.Header("Retry-After", strconv.Itoa(int(refreshInterval/time.Second)))
		c.Status(http.StatusServiceUnavailable)
	}
	return items
}

func (f *headlineFeed) latest() []headline {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if f.refreshing || now.Before(f.next) {
		return f.items
	}
	// An active reader can use the last public snapshot for one more interval.
	// First reads and requests after inactivity still wait for revalidation.
	warm := len(f.items) > 0 && now.Sub(f.next) < refreshInterval
	f.next = now.Add(refreshInterval)
	if !warm {
		if items := f.fetch(); items != nil {
			f.items = items
		}
		return f.items
	}
	f.refreshing = true
	go func() {
		items := f.fetch()
		f.mu.Lock()
		defer f.mu.Unlock()
		if items != nil {
			f.items = items
		}
		f.refreshing = false
	}()
	return f.items
}

// nil means a transient error. A successful empty response or loss of
// access replaces the immutable snapshot with an empty slice.
func (f *headlineFeed) fetch() []headline {
	client := http.Client{
		Timeout:       2500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Get(f.endpoint)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return nil
	}
	if res.StatusCode != http.StatusOK {
		return []headline{}
	}
	var page struct {
		Headlines []headline `json:"headlines"`
	}
	// Bound the complete seven-day public snapshot by bytes, not article count.
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, &page) != nil || page.Headlines == nil {
		return nil
	}
	seen := map[string]bool{}
	items := make([]headline, 0, len(page.Headlines))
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
		items = append(items, item)
	}
	return items
}
