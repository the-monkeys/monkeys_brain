package topicsemantics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const maxResponseBytes = 4 << 20

// ESConfig configures an EXISTING text_embedding inference endpoint. This code
// never creates endpoints, downloads models, or changes cluster configuration.
// Model.ID must identify operator-pinned weights, not a mutable provider alias.
type ESConfig struct {
	Enabled             bool
	BaseURL, EndpointID string
	Model               ModelSpec
	// Optional standard Elasticsearch Authorization header, copied at construction.
	Authorization string
	// Optional provider-supported input_type. Empty uses endpoint task settings.
	InputType string
	Transport http.RoundTripper
	// One deadline covers the metadata GET and inference POST together.
	// Default 5 seconds; maximum 30 seconds. The caller's shorter deadline wins.
	Timeout time.Duration
	// Default 16, maximum MaxBatch. No automatic chunking or application retries.
	MaxBatch int
}
type ESInference struct {
	client                                         *http.Client
	endpoint, endpointID, authorization, inputType string
	model                                          ModelSpec
	timeout                                        time.Duration
	maxBatch                                       int
}

func NewESInference(cfg ESConfig) (*ESInference, error) {
	if !cfg.Enabled {
		return nil, ErrDisabled
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		!stableID.MatchString(cfg.EndpointID) || cfg.EndpointID == "." || cfg.EndpointID == ".." || !modelOK(cfg.Model) ||
		!textOK(cfg.Authorization, 8192, false) {
		return nil, ErrInvalidInput
	}
	switch cfg.InputType {
	case "", "ingest", "search", "classification", "clustering":
	default:
		return nil, ErrInvalidInput
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.MaxBatch == 0 {
		cfg.MaxBatch = 16
	}
	if cfg.Timeout <= 0 || cfg.Timeout > 30*time.Second || cfg.MaxBatch < 1 || cfg.MaxBatch > MaxBatch {
		return nil, ErrInvalidInput
	}
	transport := cfg.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	u.Path = "/_inference/text_embedding/" + cfg.EndpointID
	client := &http.Client{Transport: transport, Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &ESInference{client: client, endpoint: u.String(), endpointID: cfg.EndpointID, authorization: cfg.Authorization, inputType: cfg.InputType, model: cfg.Model, timeout: cfg.Timeout, maxBatch: cfg.MaxBatch}, nil
}
func (e *ESInference) Model() ModelSpec {
	if e == nil {
		return ModelSpec{}
	}
	return e.model
}
func (e *ESInference) Embed(ctx context.Context, input []string) ([]Embedding, error) {
	if e == nil {
		return nil, ErrDisabled
	}
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	if len(input) == 0 || len(input) > e.maxBatch {
		return nil, ErrInvalidInput
	}
	total := 0
	for _, s := range input {
		if !utf8.ValidString(s) || len(s) > MaxInputBytes || strings.TrimSpace(s) == "" {
			return nil, ErrInvalidInput
		}
		total += len(s)
	}
	if total > 256<<10 {
		return nil, ErrInvalidInput
	}
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	if err := e.verifyModel(ctx); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(struct {
		Input     []string `json:"input"`
		InputType string   `json:"input_type,omitempty"`
	}{input, e.inputType})
	raw, err := e.request(ctx, http.MethodPost, body)
	if err != nil {
		return nil, err
	}
	var response struct {
		TextEmbedding []struct {
			Embedding []*float64 `json:"embedding"`
		} `json:"text_embedding"`
		ModelID *string `json:"model_id,omitempty"`
	}
	if err = decodeUniqueJSON(raw, &response, true); err != nil {
		return nil, ErrInvalidResponse
	}
	if response.ModelID != nil && *response.ModelID != e.model.ID {
		return nil, ErrModelMismatch
	}
	if len(response.TextEmbedding) != len(input) {
		return nil, ErrInvalidResponse
	}
	out := make([]Embedding, len(input))
	for i, item := range response.TextEmbedding {
		if len(item.Embedding) != e.model.Dimensions {
			return nil, ErrInvalidVector
		}
		v := make([]float64, len(item.Embedding))
		for j, x := range item.Embedding {
			if x == nil {
				return nil, ErrInvalidVector
			}
			v[j] = *x
		}
		v, err = NormalizeVector(v, e.model.Dimensions)
		if err != nil {
			return nil, err
		}
		out[i] = Embedding{Model: e.model, Vector: v}
	}
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	return out, nil
}
func (e *ESInference) verifyModel(ctx context.Context) error {
	raw, err := e.request(ctx, http.MethodGet, nil)
	if err != nil {
		return err
	}
	var response struct {
		Endpoints []struct {
			InferenceID string `json:"inference_id"`
			TaskType    string `json:"task_type"`
			Service     string `json:"service"`
			Settings    struct {
				ModelID       string `json:"model_id"`
				Dimensions    *int   `json:"dimensions"`
				EmbeddingSize *int   `json:"embedding_size"`
			} `json:"service_settings"`
		} `json:"endpoints"`
	}
	// Service settings have provider-specific additional fields. Relevant identity
	// fields are mandatory; unknown fields are ignored, duplicate JSON keys are not.
	if decodeUniqueJSON(raw, &response, false) != nil || len(response.Endpoints) != 1 {
		return ErrInvalidResponse
	}
	ep := response.Endpoints[0]
	if ep.InferenceID != e.endpointID || ep.TaskType != "text_embedding" || ep.Service == "" {
		return ErrInvalidResponse
	}
	if ep.Settings.ModelID != e.model.ID {
		return ErrModelMismatch
	}
	for _, dimension := range []*int{ep.Settings.Dimensions, ep.Settings.EmbeddingSize} {
		if dimension != nil && *dimension != e.model.Dimensions {
			return ErrModelMismatch
		}
	}
	return nil
}
func (e *ESInference) request(ctx context.Context, method string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalidInput
	}
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.authorization != "" {
		req.Header.Set("Authorization", e.authorization)
	}
	response, err := e.client.Do(req)
	if err != nil {
		return nil, failure(Unavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// Inference input rejection is actionable per article (e.g. token
		// limits). Endpoint metadata failures remain provider unavailability.
		// Never read or surface the upstream error body, and never retry here.
		if method == http.MethodPost && (response.StatusCode == http.StatusRequestEntityTooLarge || response.StatusCode == http.StatusUnprocessableEntity) {
			return nil, ErrInvalidInput
		}
		return nil, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, failure(Unavailable, err)
	}
	if len(raw) > maxResponseBytes {
		return nil, ErrInvalidResponse
	}
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	return raw, nil
}

// Reject duplicate keys, invalid UTF-8, trailing JSON and excessive nesting before
// decoding. encoding/json alone silently accepts duplicate keys and null floats.
func decodeUniqueJSON(raw []byte, out any, strict bool) error {
	if !utf8.Valid(raw) {
		return ErrInvalidResponse
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := uniqueValue(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrInvalidResponse
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	if strict {
		d.DisallowUnknownFields()
	}
	if err := d.Decode(out); err != nil {
		return ErrInvalidResponse
	}
	return nil
}
func uniqueValue(d *json.Decoder, depth int) error {
	if depth > 32 {
		return ErrInvalidResponse
	}
	token, err := d.Token()
	if err != nil {
		return ErrInvalidResponse
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		keys := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return ErrInvalidResponse
			}
			s, ok := key.(string)
			if !ok || keys[s] {
				return ErrInvalidResponse
			}
			keys[s] = true
			if err := uniqueValue(d, depth+1); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return ErrInvalidResponse
		}
	case '[':
		for d.More() {
			if err := uniqueValue(d, depth+1); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return ErrInvalidResponse
		}
	default:
		return ErrInvalidResponse
	}
	return nil
}
