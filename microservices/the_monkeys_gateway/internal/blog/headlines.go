package blog

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// The Gateway reads only Orbiter's public feed. Both routes share one snapshot.
func registerOrbiterFeed(router *gin.Engine, limit gin.HandlerFunc) {
	feed := &headlineFeed{endpoint: os.Getenv("ORBITER_HEADLINES_URL")}
	if feed.endpoint != "" {
		// Share one cold read with early visitors without blocking unrelated routes.
		go feed.latest()
	}
	router.GET("/api/v2/orbiter/headlines", limit, feed.serve)
	router.GET("/api/v2/orbiter/stories/:id", limit, feed.story)
}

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
	Generated   *time.Time `json:"generated_at,omitempty"`
	FirstSeen   *time.Time `json:"first_seen_at,omitempty"`
	Indexable   bool       `json:"seo_eligible"`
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
	refreshing chan struct{}
	items      []headline
	verified   time.Time
}

// A long outage limits how long we trust old permissions, not how long
// an eligible story can live. A successful refresh renews the whole snapshot.
const maxUnverifiedAge = 7 * 24 * time.Hour
const refreshInterval = 4 * time.Second

func (h headline) card() headline {
	h.Paragraphs = nil
	return h
}

func (h headline) validBrief() bool {
	if !h.Substantive || (h.Status != "editorial_brief" && h.Status != "automated_brief") ||
		h.Reviewed == nil || h.Reviewed.IsZero() || h.Reviewed.After(time.Now()) || len(h.Paragraphs) < 2 {
		return false
	}
	for _, p := range h.Paragraphs {
		if strings.TrimSpace(p) == "" {
			return false
		}
	}
	return true
}

// Resolve only from the same public snapshot as the listing. User-provided
// URLs and publisher pages are never requested by the reader.
func (f *headlineFeed) story(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	items := f.snapshot(c)
	if items == nil {
		return
	}
	for _, item := range items {
		if item.ID != c.Param("id") {
			continue
		}
		related := make([]headline, 0, 4)
		for _, other := range items {
			if other.ID != item.ID && other.Category == item.Category {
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
	visible := make([]headline, 0, limit)
	total := 0
	hasBriefs := false
	for _, item := range items {
		if (indexOnly && !item.Substantive) || (query != "" && !strings.Contains(strings.ToLower(item.Title+" "+item.Publisher+" "+item.Category+" "+item.Author), query)) {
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
		hasBriefs = hasBriefs || item.Substantive
		if len(visible) < limit {
			visible = append(visible, item.card())
		}
	}
	// Preserve the empty feed contract while reporting briefs beyond the first page.
	var availability *bool
	if total > 0 {
		availability = &hasBriefs
	}
	// Revalidate the exact visible window, including edits at the same URL.
	body, _ := json.Marshal(struct {
		Headlines  []headline     `json:"headlines"`
		Total      int            `json:"total,omitempty"`
		HasBriefs  *bool          `json:"has_briefs,omitempty"`
		Publishers map[string]int `json:"publishers,omitempty"`
		Categories map[string]int `json:"categories,omitempty"`
	}{visible, total, availability, publishers, categories})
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
	now := time.Now()
	if !f.verified.IsZero() && now.Sub(f.verified) >= maxUnverifiedAge {
		f.items = nil
	}
	items := f.items
	if now.Before(f.next) {
		f.mu.Unlock()
		return items
	}
	done := f.refreshing
	if done == nil {
		done = make(chan struct{})
		f.refreshing = done
		go f.refresh(now)
	}
	warm := now.Sub(f.next) < 2*refreshInterval
	f.mu.Unlock()

	// Only a first load needs the entire scan. After an idle spell give quick
	// edits and withdrawals a chance to land before serving the last good read.
	if items == nil {
		<-done
	} else if warm {
		return items
	} else {
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items
}

func (f *headlineFeed) refresh(start time.Time) {
	items := f.fetch()
	f.mu.Lock()
	defer f.mu.Unlock()
	completed := time.Now()
	f.next = completed.Add(refreshInterval)
	if items != nil {
		f.items, f.verified = items, completed
		f.next = completed.Add(min(15*time.Second, max(refreshInterval, 4*completed.Sub(start))))
	}
	close(f.refreshing)
	f.refreshing = nil
}

// nil means a transient error. A successful empty response or loss of
// access replaces the immutable snapshot with an empty slice.
func (f *headlineFeed) fetch() []headline {
	client := http.Client{
		Timeout:       9 * time.Second,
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
	// Bound the public snapshot by bytes, not publication date.
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, &page) != nil || page.Headlines == nil {
		return nil
	}
	seen := map[string]bool{}
	// A missing or invalid launch time must never index the archive.
	launch, _ := time.Parse(time.RFC3339, os.Getenv("ORBITER_SEO_START_AT"))
	now := time.Now()
	items := make([]headline, 0, len(page.Headlines))
	for _, item := range page.Headlines {
		u, err := url.Parse(item.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			seen[item.URL] || item.Published.IsZero() || item.Published.After(now) ||
			strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Publisher) == "" {
			continue
		}
		seen[item.URL] = true
		hash := sha256.Sum256([]byte(item.URL))
		item.ID = fmt.Sprintf("%x", hash[:12])
		item.Intro, item.Generated = "", nil
		if item.validBrief() {
			item.Intro = item.Paragraphs[0]
			// The reader's versioned projection shares one timestamp column.
			if item.Status == "automated_brief" {
				item.Generated, item.Reviewed = item.Reviewed, nil
			}
		} else {
			item.Paragraphs, item.Reviewed, item.Substantive, item.Status = nil, nil, false, "headline_only"
		}
		item.Indexable = item.Substantive && !launch.IsZero() && !item.Published.Before(launch) &&
			item.FirstSeen != nil && !item.FirstSeen.Before(launch) && !item.FirstSeen.After(now)
		item.FirstSeen = nil // Keep capture history internal.
		if img, err := url.Parse(item.Image); err != nil || img.Scheme != "https" || img.Hostname() == "" || img.User != nil || strings.TrimSpace(item.Credit) == "" {
			item.Image, item.Credit = "", ""
		}
		items = append(items, item)
	}
	return items
}
