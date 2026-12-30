package services

import (
	"context"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"testing"
)

func (s *stubDB) ListPublicDiscussionIDs(context.Context, string) ([]string, string, error) {
	return nil, "", s.err
}

type catalogDB struct {
	stubDB
	before string
}

func (s *catalogDB) ListPublicDiscussionIDs(_ context.Context, before string) ([]string, string, error) {
	s.before = before
	return []string{"safe"}, "safe", nil
}
func TestPublicCatalogRPCOnlyForwardsCursor(t *testing.T) {
	db := &catalogDB{}
	got, err := NewDiscussionService(db, nil).PublicDiscussionCatalog(context.Background(), &pb.PublicDiscussionCatalogReq{BeforeId: "cursor"})
	if err != nil || db.before != "cursor" || len(got.GetDiscussionIds()) != 1 || got.GetNextCursor() != "safe" {
		t.Fatalf("%v %v before=%q", got, err, db.before)
	}
	fields := (&pb.PublicDiscussionCatalogReq{}).ProtoReflect().Descriptor().Fields()
	if fields.Len() != 1 || string(fields.Get(0).Name()) != "before_id" {
		t.Fatal("public export accepts identity or unbounded input")
	}
}
