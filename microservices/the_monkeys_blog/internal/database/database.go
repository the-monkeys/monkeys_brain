package database

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/esapi"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/constants"
	"go.uber.org/zap"
)

func NewESClient(url, username, password string, log *zap.SugaredLogger) (*elasticsearch.Client, error) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{url},
		Username:  username,
		Password:  password,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // Disable SSL certificate verification (for testing)
			},
			MaxIdleConnsPerHost:   10, // Set the maximum number of idle connections per host
			MaxIdleConns:          10, // Set the maximum number of idle connections
			IdleConnTimeout:       90, // Set the maximum amount of time an idle connection will remain idle before closing itself
			TLSHandshakeTimeout:   10, // Set the maximum amount of time waiting to wait for a TLS handshake
			ExpectContinueTimeout: 1,  // Set the maximum amount of time to wait for an HTTP/1.1 100-continue response
		},
	})
	if err != nil {
		return nil, err
	}

	// A node can answer pings for minutes while the article primary recovers.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := waitForArticleIndex(ctx, client, 3*time.Second); err != nil {
		return nil, err
	}
	log.Info("Elasticsearch article index check passed")
	return client, nil
}

func waitForArticleIndex(ctx context.Context, client *elasticsearch.Client, interval time.Duration) error {
	size, limit, partial := 0, 1, false
	req := esapi.SearchRequest{
		Index: []string{constants.ElasticsearchBlogIndex},
		Size:  &size, TerminateAfter: &limit, AllowPartialSearchResults: &partial,
	}
	for {
		res, err := req.Do(ctx, client)
		if err == nil {
			var probe struct {
				Error    struct{ Type string }
				TimedOut bool                             `json:"timed_out"`
				Shards   struct{ Successful, Failed int } `json:"_shards"`
			}
			decodeErr := json.NewDecoder(res.Body).Decode(&probe)
			res.Body.Close()
			switch {
			case res.StatusCode == http.StatusOK:
				if decodeErr == nil && !probe.TimedOut && probe.Shards.Successful > 0 && probe.Shards.Failed == 0 {
					return nil
				}
			case res.StatusCode == http.StatusNotFound && probe.Error.Type == "index_not_found_exception":
				// A fresh installation creates the index on its first write.
				return nil
			case res.StatusCode < 500 && res.StatusCode != http.StatusTooManyRequests:
				return fmt.Errorf("article index check returned HTTP %d", res.StatusCode)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for article index: %w", ctx.Err())
		case <-time.After(interval):
		}
	}
}
