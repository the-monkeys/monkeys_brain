// Package blogsearch implements the search-v2 (Phase 3) blog search and
// suggest endpoints at the gateway tier.
//
// Design rationale:
//
//  1. Why query Elasticsearch directly from the gateway?
//     The blog gRPC service exposes only typed metadata search RPCs that
//     are heavily coupled to the v2 document shape. Reusing them would
//     either require an intrusive proto change (new RPC + regenerated
//     stubs across every service) or returning untyped `google.protobuf.Any`
//     wrappers that the gateway must immediately decode. Going direct
//     keeps the blast radius of search-v2 inside the gateway, where the
//     cache, rate limit, and observability already live.
//
//  2. Why hit the alias, not the physical index?
//     The Phase 2 cut-over swings `the_monkeys_blogs` between
//     `..._v2` and `..._v3` atomically. Targeting the alias means this
//     code keeps working through rollbacks with no redeploy.
//
//  3. Read-only by design. This package only issues `_field_caps` and `_search`. No bulk,
//     no scroll, no index writes — even by accident — so it cannot
//     corrupt the corpus during an incident.
package blogsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/the-monkeys/the_monkeys/config"
	"go.uber.org/zap"
)

// BlogIndexAlias is the public alias the rest of the platform reads
// from. Centralised so the swap script and search handlers agree.
const BlogIndexAlias = "the_monkeys_blogs"

// Client wraps an Elasticsearch HTTP client with a context-bounded
// transport. Constructed once at gateway boot.
type Client struct {
	es      *elasticsearch.Client
	mapping inFlight[string]
	log     *zap.SugaredLogger
}

// NewClient builds a Client. Caller contexts bound headers and body reads.
// A shorter transport timeout would discard valid searches and retry them
// within the same request budget. Returns a usable (but degraded) Client
// on dial failure so the search handler can fall back to a 503.
func NewClient(cfg *config.Config, log *zap.SugaredLogger) *Client {
	// Prefer Host (OPENSEARCH_OS_HOST) so we line up with the rest of
	// the platform — blog & activity services dial Host too. Address
	// (OPENSEARCH_ADDRESS) is the host-facing override used by local
	// scripts; only fall back to it when Host is unset so dev tooling
	// keeps working outside docker compose.
	addr := cfg.Opensearch.Host
	if addr == "" {
		addr = cfg.Opensearch.Address
	}
	if addr == "" {
		log.Warn("blogsearch: no opensearch address configured; v2 blog search disabled")
		return &Client{log: log}
	}

	transport := &http.Transport{
		MaxConnsPerHost:     32, // Queue excess work within the caller's deadline.
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}

	es, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses:    []string{addr},
		Username:     cfg.Opensearch.Username,
		Password:     cfg.Opensearch.Password,
		Transport:    transport,
		DisableRetry: true, // Never multiply load on an overloaded index.
	})
	if err != nil {
		log.Warnw("blogsearch: ES client init failed; v2 blog search disabled", "err", err)
		return &Client{log: log}
	}

	// Cheap eager ping so misconfiguration surfaces at boot, not the
	// first user query. We don't fail boot on error — search must
	// still serve traffic during a transient outage.
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if res, perr := es.Info(es.Info.WithContext(pingCtx)); perr != nil {
		log.Warnw("blogsearch: ES ping failed at boot", "addr", addr, "err", perr)
	} else {
		if err := res.Body.Close(); err != nil {
			log.Debugw("blogsearch: close ping response", "err", err)
		}
		log.Infow("blogsearch: connected", "addr", addr, "alias", BlogIndexAlias)
	}

	return &Client{es: es, log: log}
}

// Available reports whether the underlying ES client is usable.
// Handlers check this before issuing a request and return a 503 when
// false, so we never write a confusing 500 during a known outage.
func (c *Client) Available() bool {
	return c != nil && c.es != nil
}

// errSearchUnavailable is returned when the ES client is missing
// (mis-config at boot). Handlers map it to 503.
var errSearchUnavailable = errors.New("blogsearch: backend unavailable")

// The read alias can move between a v2 text + keyword mapping and a v3
// keyword mapping. Resolve only these two fields on a search cache miss.
func (c *Client) blogIDSortField(ctx context.Context) (string, error) {
	fields := []string{"blog_id", "blog_id.keyword"}
	res, err := c.es.FieldCaps(
		c.es.FieldCaps.WithContext(ctx), c.es.FieldCaps.WithIndex(BlogIndexAlias),
		c.es.FieldCaps.WithFields(fields...), c.es.FieldCaps.WithIncludeUnmapped(true),
	)
	if err != nil {
		return "", fmt.Errorf("blogsearch: field capabilities: %w", err)
	}
	defer c.closeResponse(res.Body)
	if res.IsError() {
		return "", fmt.Errorf("blogsearch: field capabilities: %s", res.Status())
	}
	var caps struct {
		Fields map[string]map[string]struct {
			Aggregatable    bool     `json:"aggregatable"`
			NonAggregatable []string `json:"non_aggregatable_indices"`
		} `json:"fields"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&caps); err != nil {
		return "", fmt.Errorf("blogsearch: decode field capabilities: %w", err)
	}
	for _, field := range fields {
		types := caps.Fields[field]
		keyword := types["keyword"]
		if len(types) == 1 && keyword.Aggregatable && len(keyword.NonAggregatable) == 0 {
			return field, nil
		}
	}
	return "", errors.New("blogsearch: no sortable blog ID field")
}

func (c *Client) closeResponse(body io.Closer) {
	if err := body.Close(); err != nil {
		c.log.Debugw("blogsearch: close ES response", "err", err)
	}
}
