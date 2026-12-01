package topicsemantics

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrivateArticleCannotContactRealHTTPAdapter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }))
	defer srv.Close()
	e, err := NewESInference(ESConfig{Enabled: true, BaseURL: srv.URL, EndpointID: "endpoint-v1", Model: testModel})
	if err != nil {
		t.Fatal(err)
	}
	a := article()
	a.PublicEligible = false
	a.Title = "PRIVATE text"
	a.SourceID = "PRIVATE identity"
	_, err = Classify(context.Background(), e, a, nil, Thresholds{MinConfidence: .8, MinMargin: .1})
	if !errors.Is(err, ErrIneligible) || calls.Load() != 0 || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("private input escaped: %v calls=%d", err, calls.Load())
	}
}
func TestAdapterBoundedDeadlineAndCancellationDuringTransport(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		t.Run(map[bool]string{true: "cancel", false: "timeout"}[cancelEarly], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			var calls atomic.Int32
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			e, err := NewESInference(ESConfig{Enabled: true, BaseURL: "http://configured.invalid", EndpointID: "endpoint-v1", Model: testModel, Timeout: 30 * time.Millisecond, Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := e.Embed(ctx, []string{"public"}); done <- err }()
			<-started
			if cancelEarly {
				cancel()
			}
			select {
			case err := <-done:
				want := context.DeadlineExceeded
				if cancelEarly {
					want = context.Canceled
				}
				if !errors.Is(err, ErrUnavailable) || !errors.Is(err, want) || calls.Load() != 1 {
					t.Fatalf("wrong cancellation: %v calls=%d", err, calls.Load())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("adapter failed to bound request")
			}
		})
	}
}
func TestAdapterNeverFollowsRedirectWithCredentials(t *testing.T) {
	var escaped atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { escaped.Add(1) }))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 307) }))
	defer origin.Close()
	e, err := NewESInference(ESConfig{Enabled: true, BaseURL: origin.URL, EndpointID: "endpoint-v1", Model: testModel, Authorization: "ApiKey private-key"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Embed(context.Background(), []string{"public"})
	if !errors.Is(err, ErrUnavailable) || escaped.Load() != 0 || strings.Contains(err.Error(), "private-key") {
		t.Fatalf("redirect escape: %v", err)
	}
}
func TestAdapterRejectsDuplicateKeysOversizedBodiesAndResponseModel(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"duplicate", "{\"text_embedding\":[{\"embedding\":[1,0]}],\"text_embedding\":[{\"embedding\":[0,1]}]}"},
		{"response-model", "{\"model_id\":\"other\",\"text_embedding\":[{\"embedding\":[1,0]}]}"},
		{"oversized", strings.Repeat(" ", maxResponseBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					writeJSON(w, metadata(testModel.ID))
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			e, err := NewESInference(ESConfig{Enabled: true, BaseURL: srv.URL, EndpointID: "endpoint-v1", Model: testModel})
			if err != nil {
				t.Fatal(err)
			}
			_, err = e.Embed(context.Background(), []string{"public"})
			if err == nil {
				t.Fatal("accepted invalid response")
			}
		})
	}
}
func TestAdapterRechecksPinBeforeEachBatchAndRejectsMetadataDimensions(t *testing.T) {
	var gets, posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			n := gets.Add(1)
			if n == 1 {
				writeJSON(w, metadata(testModel.ID))
				return
			}
			writeJSON(w, map[string]any{"endpoints": []any{map[string]any{"inference_id": "endpoint-v1", "task_type": "text_embedding", "service": "elasticsearch", "service_settings": map[string]any{"model_id": testModel.ID, "dimensions": 3}}}})
			return
		}
		posts.Add(1)
		writeJSON(w, map[string]any{"text_embedding": []any{map[string]any{"embedding": []float64{1, 0}}}})
	}))
	defer srv.Close()
	e, err := NewESInference(ESConfig{Enabled: true, BaseURL: srv.URL, EndpointID: "endpoint-v1", Model: testModel})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Embed(context.Background(), []string{"one"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.Embed(context.Background(), []string{"two"})
	if !errors.Is(err, ErrModelMismatch) || posts.Load() != 1 || gets.Load() != 2 {
		t.Fatalf("cached or ignored model pin: %v", err)
	}
}
func TestInferenceVectorsAndDefinitionFingerprintsStayBoundTogether(t *testing.T) {
	e := &controlledEmbedder{model: testModel, vector: []float64{3, 4}}
	definitions := []SenseDefinition{sense("ai-model", "AI language models")}
	got, err := EmbedSenseDefinitions(context.Background(), e, definitions)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	fp, _ := FingerprintSense(definitions[0])
	if got[0].Fingerprint != fp || got[0].Sense != definitions[0] || math.Abs(got[0].Embedding.Vector[0]-.6) > 1e-12 {
		t.Fatalf("wrong definition binding %+v", got)
	}
}
