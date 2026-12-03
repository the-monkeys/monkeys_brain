package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestInstalledCLIUsesEnvironmentWithoutRepository(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TOPIC_SENSES_CONFIG_MODE", "environment")
	t.Setenv("TOPIC_SEMANTICS_INDEX", "container-definitions")
	t.Setenv("TOPIC_SEMANTICS_MODEL_ID", "container-model-fixture")
	t.Setenv("TOPIC_SEMANTICS_DIMENSIONS", "384")
	viper.Reset()
	t.Cleanup(viper.Reset)
	deps := offlineDeps(t)
	deps.loadConfig = loadRootConfig
	var out, diagnostics bytes.Buffer
	code := run(context.Background(), []string{"--mapping", "--replicas", "0"}, strings.NewReader(""), &out, &diagnostics, deps)
	if code != 0 {
		t.Fatalf("installed CLI mapping failed: %s", diagnostics.String())
	}
	var mapping map[string]any
	if json.Unmarshal(out.Bytes(), &mapping) != nil {
		t.Fatal("mapping output is not clean JSON")
	}
	aliases := mapping["aliases"].(map[string]any)
	if _, exists := aliases["container-definitions"]; !exists {
		t.Fatal("environment configuration was not loaded")
	}
}
