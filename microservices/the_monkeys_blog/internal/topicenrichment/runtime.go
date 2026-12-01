package topicenrichment

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
	"github.com/the-monkeys/the_monkeys/config"
	"go.uber.org/zap"
)

type Source interface {
	SourceCatalogue
	TopicSemanticTransport() topicvectors.Doer
}
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var ErrRuntimeUnavailable = errors.New("topic enrichment runtime unavailable")

// PostgresDSN never logs credentials. TLS is required unless an operator chooses
// another supported mode explicitly (disable is useful for the local fixture).
func PostgresDSN(db config.Database, sslMode string) (string, error) {
	if strings.TrimSpace(db.DBHost) == "" || db.DBPort < 1 || db.DBPort > 65535 || db.DBName == "" || db.DBUsername == "" {
		return "", ErrInvalid
	}
	if sslMode == "" {
		sslMode = "require"
	}
	switch sslMode {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return "", ErrInvalid
	}
	endpoint := url.URL{Scheme: "postgres", Host: net.JoinHostPort(db.DBHost, strconv.Itoa(db.DBPort)), Path: "/" + db.DBName, User: url.UserPassword(db.DBUsername, db.DBPassword)}
	query := url.Values{"sslmode": []string{sslMode}, "connect_timeout": []string{"5"}, "application_name": []string{"monkeys-topic-semantics"}}
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// Start is strictly opt-in and does not migrate tables, create indexes, provision
// models, or alter publishing. Its errors are safe to log without underlying text.
func Start(ctx context.Context, cfg *config.Config, source Source, log *zap.SugaredLogger) (func(), error) {
	noop := func() {}
	if cfg == nil {
		return noop, ErrInvalid
	}
	if !cfg.TopicSemantics.Enabled {
		return noop, nil
	}
	if cfg.TopicSemantics.Validate() != nil || source == nil {
		return noop, ErrInvalid
	}
	settings := cfg.TopicSemantics
	transport := source.TopicSemanticTransport()
	if transport == nil {
		return noop, ErrInvalid
	}
	if log == nil {
		log = zap.NewNop().Sugar()
	}
	embeddingURL := cfg.Opensearch.Host
	var embeddingTransport http.RoundTripper = roundTripperFunc(transport.Do)
	if settings.EmbeddingBaseURL != "" {
		embeddingURL = settings.EmbeddingBaseURL
		embeddingTransport = http.DefaultTransport
	}
	guarded, guardErr := NewPublicSourcePolicy(source, settings.PublicAPIURL, nil)
	if guardErr != nil {
		return noop, guardErr
	}
	inference, err := topicsemantics.NewESInference(topicsemantics.ESConfig{Enabled: true, BaseURL: embeddingURL, EndpointID: settings.InferenceEndpoint, Model: topicsemantics.ModelSpec{ID: settings.ModelID, Dimensions: settings.Dimensions}, Transport: embeddingTransport, Timeout: 5 * time.Second, MaxBatch: 16})
	if err != nil {
		return noop, ErrInvalid
	}
	index, err := topicvectors.New(settings.Index, settings.ModelID, settings.Dimensions, transport)
	if err != nil {
		return noop, ErrInvalid
	}
	dsn, err := PostgresDSN(cfg.Postgresql.PrimaryDB, settings.DBSSLMode)
	if err != nil {
		return noop, ErrInvalid
	}
	pool, err := sql.Open("postgres", dsn)
	if err != nil {
		return noop, ErrRuntimeUnavailable
	}
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)
	pool.SetConnMaxLifetime(5 * time.Minute)
	registry, err := NewSQLRegistry(pool)
	if err != nil {
		pool.Close()
		return noop, ErrInvalid
	}
	processor, err := New(guarded, registry, inference, index, topicsemantics.Thresholds{MinConfidence: settings.MinSimilarity, MinMargin: settings.MinMargin}, settings.Index+"/"+settings.InferenceEndpoint+"/"+embeddingURL)
	if err != nil {
		pool.Close()
		return noop, ErrInvalid
	}
	runner, err := NewRunner(guarded, processor, settings.BatchSize)
	if err != nil {
		pool.Close()
		return noop, ErrInvalid
	}
	workerCtx, cancel := context.WithCancel(ctx)
	var stopOnce sync.Once
	go func() {
		defer pool.Close()
		preflight := func(parent context.Context) error {
			startupCtx, cancelStartup := context.WithTimeout(parent, 10*time.Second)
			defer cancelStartup()
			if pool.PingContext(startupCtx) != nil {
				return ErrRuntimeUnavailable
			}
			var present bool
			if pool.QueryRowContext(startupCtx, `SELECT to_regclass('topic_senses') IS NOT NULL`).Scan(&present) != nil || !present {
				return ErrRuntimeUnavailable
			}
			if index.Validate(startupCtx) != nil {
				return ErrRuntimeUnavailable
			}
			return nil
		}
		run := func(parent context.Context) error {
			return runner.Run(parent, time.Duration(settings.IntervalSeconds)*time.Second, func(batch Batch, batchErr error) {
				log.Infow("topic enrichment batch", "processed", batch.Processed, "updated", batch.Updated, "assigned", batch.Assigned, "skipped", batch.Skipped, "cycle_visited", batch.VisitedCycle, "available", batchErr == nil)
			})
		}
		_ = activateWhenReady(workerCtx, 30*time.Second, preflight, run, func() { log.Warn("topic enrichment prerequisites unavailable; retrying in background") })
	}()
	return func() { stopOnce.Do(cancel) }, nil
}

// activateWhenReady keeps optional infrastructure I/O off the serving path and
// retries prerequisites without a tight loop or a permanent startup failure.
func activateWhenReady(ctx context.Context, delay time.Duration, preflight func(context.Context) error, run func(context.Context) error, failed func()) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := preflight(ctx); err == nil {
			return run(ctx)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if failed != nil {
			failed()
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}
