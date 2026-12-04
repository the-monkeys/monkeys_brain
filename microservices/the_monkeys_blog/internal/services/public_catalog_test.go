package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/database"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type catalogSenseFixture struct {
	calls int
	fail  error
}

func (s *catalogSenseFixture) PublicSenses(_ context.Context, labels []string) ([]topicsemantics.PublicSense, error) {
	s.calls++
	if s.fail != nil {
		return nil, s.fail
	}
	if len(labels) > 2 {
		return nil, topicregistry.ErrLimit
	}
	result := []topicsemantics.PublicSense{}
	for _, label := range labels {
		result = append(result, topicsemantics.PublicSense{TopicLabel: label, ID: label})
	}
	return result, nil
}
func TestCatalogSenseResolutionSplitsOnlyRegistryLimitFailures(t *testing.T) {
	labels := []string{}
	for i := 0; i < 7; i++ {
		labels = append(labels, fmt.Sprint(i))
	}
	registry := &catalogSenseFixture{}
	senses, err := resolveCatalogSenses(context.Background(), registry, labels)
	if err != nil || len(senses) != 7 || senses[0].ID != "0" || senses[6].ID != "6" {
		t.Fatal(senses, err)
	}
	registry = &catalogSenseFixture{fail: errors.New("SQL offline")}
	if _, err := resolveCatalogSenses(context.Background(), registry, labels); err == nil || registry.calls != 1 {
		t.Fatal("retried non-limit failure", registry.calls, err)
	}
}

type catalogRegistryFixture struct {
	publicSenseRegistry
	ids []string
	err error
}

func (r *catalogRegistryFixture) PublicCatalogIDs(context.Context, publiccatalog.Request) ([]string, error) {
	return r.ids, r.err
}
func (r *catalogRegistryFixture) PublicCatalogPartitions(context.Context, string) (publiccatalog.Manifest, error) {
	return publiccatalog.Manifest{Version: "1", Partitions: []string{"0"}}, r.err
}

type catalogMetadataFixture struct {
	database.ElasticsearchStorage
	calls int
	err   error
}

func (s *catalogMetadataFixture) GetPublicCatalogMetadata(_ context.Context, ids []string) ([]map[string]any, error) {
	s.calls++
	if len(ids) != 1 || ids[0] != "safe" {
		panic("SQL IDs lost")
	}
	return []map[string]any{{"blog_id": "safe", "title": "Headline"}}, s.err
}

func TestPublicCatalogRPCUsesSQLIdentityAndRejectsPrivateSelectors(t *testing.T) {
	for _, private := range []bool{false, true} {
		store := &catalogMetadataFixture{}
		svc := &BlogService{osClient: store, topicRegistry: &catalogRegistryFixture{ids: []string{"safe"}}}
		options, _ := json.Marshal(publiccatalog.Request{Partition: "0"})
		stream := &homepageServerStream{ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs(publiccatalog.MetadataKey, string(options)))}
		req := &pb.BlogListReq{IncludeGroupOnly: private}
		err := svc.GetBlogsMetadata(req, stream)
		if private {
			if status.Code(err) != codes.InvalidArgument || store.calls != 0 {
				t.Fatal("private selector reached catalogue", err)
			}
		} else if err != nil || store.calls != 1 {
			t.Fatal(err, store.calls)
		}
	}
}

func TestPublicCatalogRPCDoesNotFetchMissingSQLRecordsOrHideFailures(t *testing.T) {
	for _, tc := range []struct {
		ids               []string
		sqlError, esError error
		want              codes.Code
		calls             int
	}{
		{nil, nil, nil, codes.OK, 0},
		{nil, errors.New("SQL offline"), nil, codes.Unavailable, 0},
		{[]string{"safe"}, nil, errors.New("ES offline"), codes.Unavailable, 1},
	} {
		store := &catalogMetadataFixture{err: tc.esError}
		svc := &BlogService{osClient: store, topicRegistry: &catalogRegistryFixture{ids: tc.ids, err: tc.sqlError}}
		options, _ := json.Marshal(publiccatalog.Request{BlogID: "safe"})
		stream := &homepageServerStream{ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs(publiccatalog.MetadataKey, string(options)))}
		err := svc.GetBlogsMetadata(&pb.BlogListReq{}, stream)
		if status.Code(err) != tc.want || store.calls != tc.calls {
			t.Fatal(err, store.calls)
		}
	}
}
