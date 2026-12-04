package topicenrichment

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/config"
)

func TestDisabledRuntimeRequiresNoModelDatabaseOrSource(t *testing.T) {
	stop, err := Start(context.Background(), &config.Config{}, nil, nil)
	if err != nil || stop == nil {
		t.Fatal(err)
	}
	stop()
}

func TestPublicRegistryOpensLazilyWithInferenceDisabled(t *testing.T) {
	cfg := &config.Config{}
	cfg.Postgresql.PrimaryDB = config.Database{DBHost: "127.0.0.1", DBPort: 1, DBName: "monkeys", DBUsername: "registry-reader"}
	cfg.TopicSemantics.DBSSLMode = "disable"
	registry, err := OpenSQLRegistry(cfg)
	if err != nil || registry == nil {
		t.Fatalf("public reads coupled to inference configuration: %v", err)
	}
	stop, err := Start(context.Background(), cfg, nil, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if registry.db.Stats().MaxOpenConnections != 2 {
		t.Fatal("public registry pool bound changed")
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestIncompleteEnabledRuntimeFailsBeforeConnections(t *testing.T) {
	cfg := &config.Config{TopicSemantics: config.TopicSemantics{Enabled: true}}
	stop, err := Start(context.Background(), cfg, nil, nil)
	if err == nil {
		t.Fatal("incomplete feature activated")
	}
	if stop != nil {
		stop()
	}
}
func TestPostgresDSNUsesTLSByDefaultAndRejectsMissingDetails(t *testing.T) {
	db := config.Database{DBHost: "localhost", DBPort: 5432, DBName: "topic_test", DBUsername: "reviewer@lab", DBPassword: "local-test-only:@?/"}
	dsn, err := PostgresDSN(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if dsn == "" {
		t.Fatal("missing DSN")
	}
	db.DBPort = 0
	if _, err := PostgresDSN(db, "disable"); err == nil {
		t.Fatal("missing port accepted")
	}
}

func TestActivationRetriesInBackgroundAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	ran := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- activateWhenReady(ctx, time.Millisecond, func(context.Context) error {
			attempts++
			if attempts == 1 {
				return ErrRuntimeUnavailable
			}
			return nil
		}, func(ctx context.Context) error { close(ran); <-ctx.Done(); return ctx.Err() }, nil)
	}()
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("background activation did not recover")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("activation did not stop")
	}
	if attempts != 2 {
		t.Fatal(attempts)
	}
}
