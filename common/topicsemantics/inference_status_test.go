package topicsemantics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInferenceInputRejectionStatusesAreMethodSpecificAndNeverRetried(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity} {
			t.Run(fmt.Sprintf("%s-%d", method, status), func(t *testing.T) {
				original := strings.Repeat("公開された model context. ", 20)
				input := []string{original}
				before := append([]string(nil), input...)
				var requests, posts atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if r.Method == http.MethodGet && method == http.MethodPost {
						writeJSON(w, metadata(testModel.ID))
						return
					}
					if r.Method == http.MethodPost {
						posts.Add(1)
						var body struct{ Input []string }
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							t.Error(err)
						}
						if !reflect.DeepEqual(body.Input, before) {
							t.Error("inference context was truncated or rewritten")
						}
					}
					w.WriteHeader(status)
					_, _ = w.Write([]byte("SECRET upstream body containing " + original))
				}))
				defer server.Close()
				provider, err := NewESInference(ESConfig{Enabled: true, BaseURL: server.URL, EndpointID: "endpoint-v1", Model: testModel})
				if err != nil {
					t.Fatal(err)
				}
				embeddings, err := provider.Embed(context.Background(), input)
				expected := ErrUnavailable
				wantRequests := int32(1)
				wantPosts := int32(0)
				if method == http.MethodPost {
					expected = ErrInvalidInput
					wantRequests = 2
					wantPosts = 1
				}
				if !errors.Is(err, expected) || len(embeddings) != 0 || requests.Load() != wantRequests || posts.Load() != wantPosts {
					t.Fatalf("status classification/retry: err=%v requests=%d posts=%d", err, requests.Load(), posts.Load())
				}
				if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), original) || !reflect.DeepEqual(input, before) {
					t.Fatal("error leaked body or changed caller context")
				}
			})
		}
	}
}
func TestEmbedArticlePreservesInputRejectionForRunnerWithoutPartialResult(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == http.MethodGet {
			writeJSON(w, metadata(testModel.ID))
			return
		}
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte("SECRET source text"))
	}))
	defer server.Close()
	provider, err := NewESInference(ESConfig{Enabled: true, BaseURL: server.URL, EndpointID: "endpoint-v1", Model: testModel})
	if err != nil {
		t.Fatal(err)
	}
	source := article()
	original := source
	original.Tags = append([]string(nil), source.Tags...)
	embedding, fingerprint, err := EmbedArticle(context.Background(), provider, source)
	if !errors.Is(err, ErrInvalidInput) || fingerprint != "" || !reflect.DeepEqual(embedding, Embedding{}) || requests.Load() != 2 || !reflect.DeepEqual(source, original) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("article rejection contract lost: %v requests=%d", err, requests.Load())
	}
}
