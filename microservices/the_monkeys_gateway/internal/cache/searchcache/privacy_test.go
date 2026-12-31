package searchcache

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"testing"
)

func TestSearchTelemetryExcludesRawInputs(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	LogSearchEvent(zap.New(core).Sugar(), Event{Type: "user", ResultCount: 2})
	fields := logs.All()[0].ContextMap()
	for _, key := range []string{"q", "query", "cursor", "search_term"} {
		if _, ok := fields[key]; ok {
			t.Fatal("search logs contain", key)
		}
	}
}
