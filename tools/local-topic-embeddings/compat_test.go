package localembeddings

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

// Explicit opt-in: no model process or outbound calls in ordinary Go test runs.
func TestNativeCoreProviderWithLocalEnglishModel(t *testing.T) {
	base := os.Getenv("MONKEYS_LOCAL_EMBEDDINGS_TEST_URL")
	if base == "" {
		t.Skip("set the loopback helper origin explicitly")
	}
	address, err := url.Parse(base)
	if err != nil || address.Scheme != "http" || address.Hostname() != "127.0.0.1" || address.Port() == "" || address.Path != "" || address.RawQuery != "" || address.Fragment != "" || address.User != nil {
		t.Fatal("only an explicit loopback helper origin is allowed")
	}
	raw, err := os.ReadFile("model.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Repository    string `json:"repository"`
		Revision      string `json:"revision"`
		Preprocessing string `json:"preprocessing"`
		Dimensions    int    `json:"dimensions"`
	}
	if json.Unmarshal(raw, &lock) != nil || lock.Repository != "sentence-transformers/all-MiniLM-L6-v2" || lock.Dimensions != 384 {
		t.Fatal("English model lock missing")
	}
	id := lock.Repository + "@" + lock.Revision + "+" + lock.Preprocessing
	provider, err := topicsemantics.NewESInference(topicsemantics.ESConfig{
		Enabled: true, BaseURL: base, EndpointID: "monkeys-local-e5",
		Model: topicsemantics.ModelSpec{ID: id, Dimensions: 384}, InputType: "ingest", Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	embeddings, err := provider.Embed(ctx, []string{"A neural language model learns from text.", "The fashion model poses in a designer outfit."})
	if err != nil {
		t.Fatal(err)
	}
	if len(embeddings) != 2 {
		t.Fatal("wrong batch count")
	}
	for _, embedding := range embeddings {
		if embedding.Model.ID != id || len(embedding.Vector) != 384 {
			t.Fatal("provider identity/dimension mismatch")
		}
		sum := 0.0
		for _, v := range embedding.Vector {
			sum += v * v
		}
		if math.Abs(math.Sqrt(sum)-1) > 1e-6 {
			t.Fatal("embedding is not normalized")
		}
	}
	if strings.Contains(id, "query-prefix") || !strings.Contains(id, "plain") {
		t.Fatal("English model inherited E5 preprocessing")
	}
}
