// Package orbiter imports source metadata into the private editorial inbox.
// It never writes user articles or publishes content.
package orbiter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

type client struct {
	base, key string
	http      *http.Client
}

func newClient(base, key string) (*client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost"))) || strings.TrimSpace(key) == "" {
		return nil, errors.New("invalid Orbiter configuration")
	}
	return &client{strings.TrimRight(base, "/"), key, &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type item struct {
	ID        string     `json:"id"`
	ArticleID string     `json:"article_id"`
	Revision  int        `json:"revision"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	URL       string     `json:"source_url"`
	Published *time.Time `json:"source_published_at"`
	Metadata  struct {
		Rejected bool   `json:"rejected_capture"`
		Kind     string `json:"content_kind"`
	} `json:"metadata"`
}
type batch struct {
	Items []item `json:"items"`
	Next  string `json:"next_cursor"`
}

var errMissing = errors.New("unavailable source")
var errInvalid = errors.New("invalid Orbiter response")

func (c *client) get(ctx context.Context, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/"+path, nil)
	if err != nil {
		return errInvalid
	}
	req.Header.Set("Authorization", "ApiKey "+c.key)
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("Orbiter request failed")
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return errMissing
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("Orbiter returned HTTP %d", res.StatusCode)
	}
	// Reject oversized or truncated responses before advancing either cursor.
	const max = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || len(data) > max || json.Unmarshal(data, result) != nil {
		return errInvalid
	}
	return nil
}
func (c *client) page(ctx context.Context, route, cursor string) (batch, error) {
	size := 100
	if route == "articles" {
		size = 20
	}
	path := fmt.Sprintf("%s?limit=%d", route, size)
	if route == "articles" {
		path += "&visible_only=true"
	}
	if cursor != "" {
		path += "&cursor=" + url.QueryEscape(cursor)
	}
	var b batch
	if err := c.get(ctx, path, &b); err != nil {
		return b, err
	}
	if b.Items == nil || len(b.Items) > size || len(b.Next) > 512 || len(b.Items) > 0 && b.Next == cursor && cursor != "" || route != "articles" && b.Next == "" {
		return b, errInvalid
	}
	for _, a := range b.Items {
		id := a.ArticleID
		if route == "articles" {
			id = a.ID
		}
		if uuid.Validate(id) != nil || len(id) != 36 || a.Revision < 1 {
			return b, errInvalid
		}
	}
	return b, nil
}
func (a item) usable() bool {
	u, e := url.Parse(a.URL)
	return !a.Metadata.Rejected && e == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") && len(a.URL) <= 4096 && strings.TrimSpace(a.Title) != "" && len(a.Title) <= 4096
}
