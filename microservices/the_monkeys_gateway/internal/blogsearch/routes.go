package blogsearch

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/cache/searchcache"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/middleware"
	"go.uber.org/zap"
)

// Validation/back-pressure constants. All values must clamp untrusted
// input BEFORE it reaches Elasticsearch — a fuzzy multi_match over a
// 10 KB query string costs orders of magnitude more than over 40 chars.
const (
	searchQueryMinLen  = 1
	searchQueryMaxLen  = 128
	searchLimitDefault = 20
	searchLimitMax     = 50

	suggestQueryMinLen  = 2 // anything less is too noisy for autocomplete
	suggestQueryMaxLen  = 64
	suggestLimitDefault = 5
	suggestLimitMax     = 10

	searchHTTPTimeout      = 5 * time.Second
	submittedSearchTimeout = 32 * time.Second // One long index pause plus a cold query, below the website budget.
	suggestHTTPTimeout     = 300 * time.Millisecond

	searchCacheTTL  = 60 * time.Second
	suggestCacheTTL = 30 * time.Second
)

type searchPage struct {
	body  []byte
	count int
}

type Handlers struct {
	misses inFlight[searchPage]
	es     *Client
	cache  interface {
		Get(context.Context, string) (string, error)
		Set(context.Context, string, string, time.Duration)
	}
	log *zap.SugaredLogger
}

// RegisterRoutes wires the search-v2 (Phase 3) endpoints under the
// supplied gin engine. Public — no auth — because search is anonymous
// browsing. The rate limiter prevents enumeration scrapers from
// flooding the ES cluster.
func RegisterRoutes(router *gin.Engine, cfg *config.Config, cache *searchcache.Cache, log *zap.SugaredLogger) *Handlers {
	h := &Handlers{
		es:    NewClient(cfg, log),
		cache: cache,
		log:   log,
	}

	// Tighter limit than the generic /api/v2 group because search
	// queries are 5-10x more expensive than a typical metadata fetch.
	searchRL := middleware.RateLimiterMiddleware("30-S")

	blogV2 := router.Group("/api/v2/blog")
	{
		// `/search/v2` rather than overloading `/search` so the old
		// (v1) handler keeps working through the cut-over window.
		blogV2.GET("/search/v2", searchRL, h.Search)
	}

	searchV2 := router.Group("/api/v2/search")
	{
		searchV2.GET("/suggest", searchRL, h.Suggest)
	}

	return h
}

// Search handles GET /api/v2/blog/search/v2?q=&cursor=&limit=
func (h *Handlers) Search(ctx *gin.Context) {
	started := time.Now()

	q := strings.TrimSpace(ctx.Query("q"))
	// Back-compat: the v1 endpoint named the param `search_term`.
	// Accept both so the frontend can flip a single flag.
	if q == "" {
		q = strings.TrimSpace(ctx.Query("search_term"))
	}
	if len(q) < searchQueryMinLen {
		ctx.JSON(http.StatusBadRequest, gin.H{"message": "q is required"})
		return
	}
	if len(q) > searchQueryMaxLen {
		ctx.JSON(http.StatusBadRequest, gin.H{"message": "q too long"})
		return
	}

	limit, err := strconv.Atoi(ctx.DefaultQuery("limit", strconv.Itoa(searchLimitDefault)))
	if err != nil || limit <= 0 {
		ctx.JSON(http.StatusBadRequest, gin.H{"message": "invalid limit"})
		return
	}
	if limit > searchLimitMax {
		limit = searchLimitMax
	}

	cursor := ctx.Query("cursor")
	opts := SearchOpts{Query: q, Limit: limit, Cursor: cursor, CardSnippets: ctx.Query("snippets") == "card"}
	page, err := opts.page()
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"message": errInvalidCursor.Error()})
		return
	}

	if !h.es.Available() {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"message": "search temporarily unavailable"})
		return
	}

	// CacheKey folds all parts to lower case. Hex preserves every cursor
	// byte and the new namespace excludes old, unbound cached responses.
	cacheKey := searchcache.CacheKey("blog:search:v2:bound", page.QueryHash, hex.EncodeToString([]byte(cursor)), strconv.Itoa(limit))
	if opts.CardSnippets {
		cacheKey += ":card"
	}

	budget := searchHTTPTimeout
	if ctx.Query("wait") == "extended" {
		budget = submittedSearchTimeout
	}
	searchCtx, cancel := context.WithDeadline(ctx.Request.Context(), started.Add(budget))
	defer cancel()

	if cached, cErr := h.cache.Get(searchCtx, cacheKey); cErr == nil && cached != "" {
		searchcache.LogSearchEvent(h.log, searchcache.Event{
			Type:        "posts",
			Limit:       limit,
			ResultCount: -1,
			CacheHit:    true,
			Latency:     time.Since(started),
			UserID:      searchcache.HashUserID(ctx.GetString("accountId")),
		})
		ctx.Data(http.StatusOK, "application/json", []byte(cached))
		return
	}

	// Use the complete validated cache identity, including page and snippet mode.
	result, err := h.misses.do(searchCtx, cacheKey, func(work context.Context) (searchPage, error) {
		res, err := h.es.search(work, opts, page)
		if err != nil {
			return searchPage{}, err
		}
		body, err := json.Marshal(res)
		if err != nil {
			return searchPage{}, err
		}
		if work.Err() == nil {
			h.cache.Set(work, cacheKey, string(body), searchCacheTTL)
		}
		return searchPage{body: body, count: len(res.Hits)}, nil
	})
	if err != nil {
		status, msg := http.StatusInternalServerError, "search failed"
		switch {
		case searchCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
			status, msg = http.StatusGatewayTimeout, "search timed out"
		case errors.Is(err, errSearchUnavailable):
			status, msg = http.StatusServiceUnavailable, "search temporarily unavailable"
		}
		if !errors.Is(err, context.Canceled) {
			h.log.Warnw("blogsearch v2: search failed", "err", err, "query_len", len(q))
		}
		ctx.JSON(status, gin.H{"message": msg})
		return
	}

	searchcache.LogSearchEvent(h.log, searchcache.Event{
		Type:        "posts",
		Limit:       limit,
		ResultCount: result.count,
		CacheHit:    false,
		Latency:     time.Since(started),
		UserID:      searchcache.HashUserID(ctx.GetString("accountId")),
	})
	ctx.Data(http.StatusOK, "application/json", result.body)
}

// Suggest handles GET /api/v2/search/suggest?q=&limit=
//
// Suggest is intentionally cheaper than full search: smaller limit,
// shorter cache TTL is irrelevant (a suggest re-issued in the typing
// window must still hit fresh-ish data), no fuzziness, no highlights.
func (h *Handlers) Suggest(ctx *gin.Context) {
	started := time.Now()

	q := strings.TrimSpace(ctx.Query("q"))
	if len(q) < suggestQueryMinLen {
		// Empty / too-short queries return an empty list instead of
		// an error so the frontend autocomplete can call this on
		// every keystroke without special-casing.
		ctx.JSON(http.StatusOK, gin.H{"hits": []Hit{}})
		return
	}
	if len(q) > suggestQueryMaxLen {
		ctx.JSON(http.StatusBadRequest, gin.H{"message": "q too long"})
		return
	}

	limit, err := strconv.Atoi(ctx.DefaultQuery("limit", strconv.Itoa(suggestLimitDefault)))
	if err != nil || limit <= 0 {
		limit = suggestLimitDefault
	}
	if limit > suggestLimitMax {
		limit = suggestLimitMax
	}

	if !h.es.Available() {
		// Suggest fails closed — better an empty dropdown than a 5xx
		// while the user is mid-typing.
		ctx.JSON(http.StatusOK, gin.H{"hits": []Hit{}})
		return
	}

	cacheKey := searchcache.CacheKey("blog:suggest:v2", strings.ToLower(q), strconv.Itoa(limit))

	searchCtx, cancel := context.WithDeadline(ctx.Request.Context(), started.Add(suggestHTTPTimeout))
	defer cancel()

	if cached, cErr := h.cache.Get(searchCtx, cacheKey); cErr == nil && cached != "" {
		searchcache.LogSearchEvent(h.log, searchcache.Event{
			Type:        "suggest",
			Limit:       limit,
			ResultCount: -1,
			CacheHit:    true,
			Latency:     time.Since(started),
			UserID:      searchcache.HashUserID(ctx.GetString("accountId")),
		})
		ctx.Data(http.StatusOK, "application/json", []byte(cached))
		return
	}

	res, sErr := h.es.Suggest(searchCtx, SuggestOpts{Query: q, Limit: limit})
	if sErr != nil {
		h.log.Debugw("blogsearch v2: suggest failed (returning empty)", "err", sErr, "query_len", len(q))
		ctx.JSON(http.StatusOK, gin.H{"hits": []Hit{}})
		return
	}

	body, err := json.Marshal(gin.H{"hits": res.Hits})
	if err != nil {
		h.log.Warnw("blogsearch v2: encode suggestions", "err", err)
		ctx.JSON(http.StatusOK, gin.H{"hits": []Hit{}})
		return
	}
	h.cache.Set(searchCtx, cacheKey, string(body), suggestCacheTTL)

	searchcache.LogSearchEvent(h.log, searchcache.Event{
		Type:        "suggest",
		Limit:       limit,
		ResultCount: len(res.Hits),
		CacheHit:    false,
		Latency:     time.Since(started),
		UserID:      searchcache.HashUserID(ctx.GetString("accountId")),
	})
	ctx.Data(http.StatusOK, "application/json", body)
}
