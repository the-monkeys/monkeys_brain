package services

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_groups/internal/database"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type orgStore struct {
	database.GroupDB
	group  *pb.Group
	err    error
	called bool
}

func (d *orgStore) CreateOrganization(_ context.Context, req *pb.CreateGroupReq) (*pb.Group, error) {
	d.called = true
	return d.group, d.err
}
func (d *orgStore) GetOrganization(_ context.Context, req *pb.GetGroupReq) (*pb.Group, error) {
	d.called = true
	return d.group, d.err
}
func (d *orgStore) ListOrganizations(_ context.Context, req *pb.ListGroupsReq) ([]*pb.Group, int32, error) {
	d.called = true
	return nil, 0, d.err
}
func (d *orgStore) GetUserOrganizations(_ context.Context, req *pb.ListGroupsReq) ([]*pb.Group, int32, error) {
	d.called = true
	return nil, 0, d.err
}

func TestOrganizationDetailVisibility(t *testing.T) {
	for _, tc := range []struct {
		name  string
		group *pb.Group
		code  codes.Code
	}{
		{"public", &pb.Group{Visibility: "public", Status: "published"}, codes.OK},
		{"private stranger", &pb.Group{Visibility: "private", Status: "published"}, codes.NotFound},
		{"private active", &pb.Group{Visibility: "private", Status: "published", ViewerMemberStatus: "active"}, codes.OK},
		{"draft stranger", &pb.Group{Visibility: "public", Status: "draft"}, codes.NotFound},
		{"draft owner", &pb.Group{Visibility: "private", Status: "draft", ViewerRole: "organizer", ViewerMemberStatus: "active"}, codes.OK},
		{"removed manager", &pb.Group{Visibility: "private", Status: "published", ViewerRole: "co_organizer", ViewerMemberStatus: "removed"}, codes.NotFound},
		{"no group", nil, codes.NotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewGroupService(&orgStore{group: tc.group}, nil, nil, nil)
			res, err := svc.GetOrganization(context.Background(), &pb.GetGroupReq{Slug: "college", AccountId: "viewer"})
			if status.Code(err) != tc.code {
				t.Fatalf("got %v", err)
			}
			if tc.code != codes.OK && res != nil {
				t.Fatal("restricted detail returned")
			}
		})
	}
}

func TestOrganizationCreateRequiresIdentity(t *testing.T) {
	db := &orgStore{}
	svc := NewGroupService(db, nil, nil, nil)
	for _, req := range []*pb.CreateGroupReq{nil, {Name: "college", Visibility: "public"}} {
		if _, err := svc.CreateOrganization(context.Background(), req); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("got %v", err)
		}
	}
	if db.called {
		t.Fatal("unauthenticated creation reached database")
	}
}

func TestOrganizationMineIsSelfOnly(t *testing.T) {
	db := &orgStore{}
	svc := NewGroupService(db, nil, nil, nil)
	if _, err := svc.GetUserOrganizations(context.Background(), &pb.ListGroupsReq{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("got %v", err)
	}
	if _, err := svc.GetUserOrganizations(context.Background(), &pb.ListGroupsReq{AccountId: "self", Username: "other"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v", err)
	}
	if db.called {
		t.Fatal("invalid identity reached database")
	}
	if _, err := svc.GetUserOrganizations(context.Background(), &pb.ListGroupsReq{AccountId: "self"}); err != nil {
		t.Fatal(err)
	}
}

func TestOrganizationServiceForwardsFailure(t *testing.T) {
	db := &orgStore{err: status.Error(codes.Unavailable, "database unavailable")}
	svc := NewGroupService(db, nil, nil, nil)
	if _, err := svc.GetOrganization(context.Background(), &pb.GetGroupReq{Slug: "college"}); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	if _, err := svc.ListOrganizations(context.Background(), &pb.ListGroupsReq{}); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
}

type oldGroupServer struct {
	pb.UnimplementedGroupServiceServer
	creates atomic.Int32
}

func (s *oldGroupServer) CreateGroup(context.Context, *pb.CreateGroupReq) (*pb.GroupResp, error) {
	s.creates.Add(1)
	return &pb.GroupResp{}, nil
}

func TestOlderServiceRejectsOrganizationBeforeOrdinaryCreation(t *testing.T) {
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	old := &oldGroupServer{}
	pb.RegisterGroupServiceServer(server, old)
	go server.Serve(listener)
	t.Cleanup(func() { server.Stop(); listener.Close() })
	conn, err := grpc.NewClient("passthrough:///organizations", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = pb.NewGroupServiceClient(conn).CreateOrganization(context.Background(), &pb.CreateGroupReq{Name: "college"})
	if status.Code(err) != codes.Unimplemented || old.creates.Load() != 0 {
		t.Fatalf("old server: %v, creates %d", err, old.creates.Load())
	}
}
