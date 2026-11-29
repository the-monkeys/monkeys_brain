package services

import (
	"context"
	"strings"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Profiles deliberately reuse group identity rather than creating a company login.
func (s *GroupService) CreateOrganization(ctx context.Context, req *pb.CreateGroupReq) (*pb.GroupResp, error) {
	if req == nil || strings.TrimSpace(req.AccountId) == "" {
		return nil, status.Error(codes.Unauthenticated, "account id is required")
	}
	group, err := s.db.CreateOrganization(ctx, req)
	if err != nil {
		return nil, err
	}
	if group == nil {
		return nil, status.Error(codes.Internal, "failed to create organization")
	}
	return &pb.GroupResp{Message: "organization created as draft", Group: group}, nil
}

func (s *GroupService) GetOrganization(ctx context.Context, req *pb.GetGroupReq) (*pb.GroupResp, error) {
	if req == nil || strings.TrimSpace(req.Slug) == "" {
		return nil, status.Error(codes.InvalidArgument, "organization slug is required")
	}
	group, err := s.db.GetOrganization(ctx, req)
	if err != nil {
		return nil, err
	}
	if group == nil || !groupVisibleToViewer(group) {
		return nil, status.Error(codes.NotFound, "organization not found")
	}
	return &pb.GroupResp{Group: group}, nil
}

func (s *GroupService) ListOrganizations(ctx context.Context, req *pb.ListGroupsReq) (*pb.ListGroupsResp, error) {
	if req == nil {
		req = &pb.ListGroupsReq{}
	}
	groups, total, err := s.db.ListOrganizations(ctx, req)
	if err != nil {
		return nil, err
	}
	return &pb.ListGroupsResp{Groups: groups, Total: total}, nil
}

func (s *GroupService) GetUserOrganizations(ctx context.Context, req *pb.ListGroupsReq) (*pb.ListGroupsResp, error) {
	if req == nil || strings.TrimSpace(req.AccountId) == "" {
		return nil, status.Error(codes.Unauthenticated, "account id is required")
	}
	if req.Username != "" {
		return nil, status.Error(codes.InvalidArgument, "mine does not accept another user identity")
	}
	groups, total, err := s.db.GetUserOrganizations(ctx, req)
	if err != nil {
		return nil, err
	}
	return &pb.ListGroupsResp{Groups: groups, Total: total}, nil
}
