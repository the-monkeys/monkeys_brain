package topicsemantics

// SourceSnapshot is an internal optimistic-write lease, never a public response.
// Eligibility must be established by the source adapter, not by a client.
type SourceSnapshot struct {
	ID             string
	ContentSHA256  string
	RevisionSHA256 string
	Title          string
	Summary        string
	Tags           []string
	SeqNo          int64
	PrimaryTerm    int64
	PublicEligible bool
	Projection     *Projection
}

// Projection contains derived discovery metadata, separate from authored fields.
// Source adapters must verify SourceRevision before exposing PublicSense values.
type Projection struct {
	SourceRevision   string        `json:"source_revision"`
	ModelID          string        `json:"model_id"`
	RegistryRevision string        `json:"registry_revision"`
	Senses           []PublicSense `json:"senses"`
	Signature        string        `json:"signature,omitempty"`
}
type PublicSense struct {
	ID         string `json:"id"`
	Slug       string `json:"slug"`
	Label      string `json:"label"`
	Category   string `json:"category"`
	TopicID    int64  `json:"topic_id"`
	TopicLabel string `json:"topic_label"`
}
