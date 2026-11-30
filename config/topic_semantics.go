package config

import (
	"errors"
	"math"
	"net/url"
	"regexp"
	"strings"
)

// TopicSemantics is opt-in. Existing deployments with no fields remain disabled.
// Thresholds require deliberate configuration and a real-model quality review.
type TopicSemantics struct {
	PublicAPIURL      string  `mapstructure:"public_api_url"`
	EmbeddingBaseURL  string  `mapstructure:"embedding_base_url"`
	SigningKey        string  `mapstructure:"signing_key"`
	DBSSLMode         string  `mapstructure:"db_sslmode"`
	Enabled           bool    `mapstructure:"enabled"`
	Index             string  `mapstructure:"index"`
	InferenceEndpoint string  `mapstructure:"inference_endpoint"`
	ModelID           string  `mapstructure:"model_id"`
	Dimensions        int     `mapstructure:"dimensions"`
	MinSimilarity     float64 `mapstructure:"min_similarity"`
	MinMargin         float64 `mapstructure:"min_margin"`
	IntervalSeconds   int     `mapstructure:"interval_seconds"`
	BatchSize         int     `mapstructure:"batch_size"`
}

var semanticIndexName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,126}$`)

func (c TopicSemantics) Validate() error {
	switch c.DBSSLMode {
	case "", "disable", "require", "verify-ca", "verify-full":
	default:
		return errors.New("invalid topic semantics database TLS mode")
	}
	if !c.Enabled {
		return nil
	}
	public, err := url.Parse(c.PublicAPIURL)
	if err != nil || public.Host == "" || (public.Scheme != "http" && public.Scheme != "https") || public.User != nil || public.RawQuery != "" || public.Fragment != "" || strings.TrimRight(public.Path, "/") != "/api/v2" {
		return errors.New("invalid topic semantics public API URL")
	}
	if len(c.SigningKey) < 32 {
		return errors.New("topic semantics requires a private signing key")
	}
	if c.EmbeddingBaseURL != "" {
		base, err := url.Parse(c.EmbeddingBaseURL)
		if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
			return errors.New("invalid topic semantics embedding URL")
		}
	}
	if !semanticIndexName.MatchString(c.Index) || c.InferenceEndpoint == "" || c.ModelID == "" || c.Dimensions < 1 || c.Dimensions > 4096 || math.IsNaN(c.MinSimilarity) || math.IsInf(c.MinSimilarity, 0) || math.IsNaN(c.MinMargin) || math.IsInf(c.MinMargin, 0) || c.MinSimilarity <= 0 || c.MinSimilarity > 1 || c.MinMargin <= 0 || c.MinMargin > 1 || c.IntervalSeconds < 30 || c.IntervalSeconds > 86400 || c.BatchSize < 1 || c.BatchSize > 100 {
		return errors.New("invalid topic semantics configuration")
	}
	return nil
}
