package database

import (
	"context"
	"errors"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

// TopicSemanticStorage is optional. Legacy ElasticsearchStorage implementations
// and mocks do not need to implement semantic enrichment.
type TopicSemanticStorage interface {
	ListTopicSemanticSources(context.Context, int, int) ([]TopicSemanticSource, int, error)
	TopicSemanticSourceByID(context.Context, string) (TopicSemanticSource, error)
	CompareAndSetTopicSemantics(context.Context, TopicSemanticSource, TopicSemanticProjection) error
	TopicSemanticTransport() topicvectors.Doer
}

// Shared aliases keep the worker's source contract independent of this SDK package.
type TopicSemanticSource = topicsemantics.SourceSnapshot
type TopicSemanticProjection = topicsemantics.Projection
type TopicSense = topicsemantics.PublicSense

var (
	ErrTopicSemanticInvalid     = errors.New("invalid topic semantic source or projection")
	ErrTopicSemanticUnavailable = errors.New("topic semantic storage unavailable")
	ErrTopicSemanticNotFound    = errors.New("topic semantic source not found")
	ErrTopicSemanticIneligible  = errors.New("topic semantic source is not public eligible")
)
