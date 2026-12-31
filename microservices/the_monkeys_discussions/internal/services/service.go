package services

import (
	"context"
	"github.com/google/uuid"
	"github.com/the-monkeys/the_monkeys/common/searchtext"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"github.com/the-monkeys/the_monkeys/common/interservice"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/database"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/discussions"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The gateway sets this metadata on POST /discussions/:id/hide.
// Hide stays on the existing delete RPC so the contract does not need a new proto generation.
const (
	discussionActionHeader = "x-discussion-action"
	discussionActionHide   = "hide"
)

// DiscussionService is the gRPC adapter over the discussions database.
type DiscussionService struct {
	pb.UnimplementedDiscussionServiceServer
	db     database.DiscussionDB
	notify func(interservice.Message)
}

func NewDiscussionService(db database.DiscussionDB, notify func(interservice.Message)) *DiscussionService {
	return &DiscussionService{db: db, notify: notify}
}

func (s *DiscussionService) CreateDiscussion(ctx context.Context, req *pb.CreateDiscussionReq) (*pb.DiscussionResp, error) {
	if len(req.GetPollOptions()) != 0 || req.GetPollMultiple() {
		return nil, status.Error(codes.InvalidArgument, "use CreatePoll")
	}
	return s.create(ctx, req)
}
func (s *DiscussionService) CreatePoll(ctx context.Context, req *pb.CreateDiscussionReq) (*pb.DiscussionResp, error) {
	if len(req.GetPollOptions()) < 2 {
		return nil, status.Error(codes.InvalidArgument, "Add at least two options.")
	}
	return s.create(ctx, req)
}
func (s *DiscussionService) create(ctx context.Context, req *pb.CreateDiscussionReq) (*pb.DiscussionResp, error) {
	post, err := s.db.CreateDiscussion(ctx, discussions.CreateInput{
		PollOptions:  req.GetPollOptions(),
		PollMultiple: req.GetPollMultiple(),
		AccountID:    req.GetAccountId(),
		GroupSlug:    req.GetGroupSlug(),
		Body:         req.GetBody(),
		Audience:     req.GetAudience(),
		Files:        filesFromProto(req.GetFiles()),
	})
	if err != nil {
		return nil, err
	}
	return &pb.DiscussionResp{Discussion: discussionProto(post)}, nil
}

func (s *DiscussionService) ListDiscussions(ctx context.Context, req *pb.ListDiscussionsReq) (*pb.ListDiscussionsResp, error) {
	input := discussions.ListInput{
		AccountID:       req.GetAccountId(),
		GroupSlug:       req.GetGroupSlug(),
		BeforePublicID:  req.GetBeforePublicId(),
		FollowingOnly:   req.GetFollowingOnly(),
		ProfileUsername: req.GetProfileUsername(),
		ProfileReplies:  req.GetProfileReplies(),
		SearchQuery:     req.GetSearchQuery(),
		SearchReplies:   req.GetSearchReplies(),
	}
	if _, valid := input.PublicFeed(); !valid {
		return nil, status.Error(codes.InvalidArgument, "Invalid discussion feed.")
	}
	posts, err := s.db.ListDiscussions(ctx, input)
	if err != nil {
		return nil, err
	}
	out := make([]*pb.Discussion, 0, len(posts))
	for _, post := range posts {
		out = append(out, discussionProto(post))
	}
	return &pb.ListDiscussionsResp{Discussions: out, FollowingOnly: req.GetFollowingOnly(),
		ProfileUsername: req.GetProfileUsername(), ProfileReplies: req.GetProfileReplies(),
		SearchApplied: req.GetSearchQuery() != "", SearchReplies: req.GetSearchReplies()}, nil
}

func (s *DiscussionService) GetDiscussion(ctx context.Context, req *pb.DiscussionActionReq) (*pb.DiscussionResp, error) {
	if !searchtext.ValidDiscussionID(req.GetTargetReplyId()) {
		return nil, status.Error(codes.InvalidArgument, "Invalid reply ID.")
	}
	post, err := s.db.GetDiscussion(ctx, req.GetAccountId(), req.GetPublicId(), req.GetTargetReplyId())
	if err != nil {
		return nil, err
	}
	return &pb.DiscussionResp{Discussion: discussionProto(post)}, nil
}

func (s *DiscussionService) ReplyToDiscussion(ctx context.Context, req *pb.ReplyDiscussionReq) (*pb.ReplyDiscussionResp, error) {
	reply, err := s.db.ReplyToDiscussion(ctx, discussions.ReplyInput{
		AccountID:      req.GetAccountId(),
		PostPublicID:   req.GetPublicId(),
		ParentPublicID: req.GetParentPublicId(),
		Body:           req.GetBody(),
	})
	if err != nil {
		return nil, err
	}
	if s.notify != nil {
		s.notify(interservice.Message{TraceID: notificationTrace(ctx), CorrelationId: uuid.NewString(), Action: constants.DISCUSSION_REPLY, AccountId: req.GetAccountId(), DiscussionID: req.GetPublicId(), ReplyID: reply.PublicID})
	}
	return &pb.ReplyDiscussionResp{Reply: replyProto(*reply)}, nil
}

// Keep the upstream trace when present. Each published action still has
// its own stable correlation ID for replay protection.
func notificationTrace(ctx context.Context) string {
	for _, value := range metadata.ValueFromIncomingContext(ctx, "x-trace-id") {
		if id, err := uuid.Parse(value); err == nil {
			return id.String()
		}
	}
	return uuid.NewString()
}

func (s *DiscussionService) LikeDiscussion(ctx context.Context, req *pb.DiscussionActionReq) (*pb.LikeDiscussionResp, error) {
	liked, err := s.db.LikeDiscussion(ctx, req.GetAccountId(), req.GetPublicId())
	if err != nil {
		return nil, err
	}
	if liked && s.notify != nil {
		s.notify(interservice.Message{TraceID: notificationTrace(ctx), CorrelationId: uuid.NewString(), Action: constants.DISCUSSION_LIKE, AccountId: req.GetAccountId(), DiscussionID: req.GetPublicId()})
	}
	return &pb.LikeDiscussionResp{Liked: liked}, nil
}

func (s *DiscussionService) EditDiscussion(ctx context.Context, req *pb.EditDiscussionReq) (*pb.DiscussionResp, error) {
	post, err := s.db.EditDiscussion(ctx, req.GetAccountId(), req.GetPublicId(), req.GetBody())
	if err != nil {
		return nil, err
	}
	return &pb.DiscussionResp{Discussion: discussionProto(post)}, nil
}

func (s *DiscussionService) DeleteDiscussion(ctx context.Context, req *pb.DiscussionActionReq) (*pb.DiscussionResp, error) {
	var err error
	if discussionAction(ctx) == discussionActionHide {
		err = s.db.HideDiscussion(ctx, req.GetAccountId(), req.GetPublicId())
	} else {
		err = s.db.DeleteDiscussion(ctx, req.GetAccountId(), req.GetPublicId())
	}
	if err != nil {
		return nil, err
	}
	return s.GetDiscussion(ctx, req)
}

func discussionAction(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	vals := md.Get(discussionActionHeader)
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func filesFromProto(in []*pb.DiscussionFile) []discussions.File {
	out := make([]discussions.File, 0, len(in))
	for _, f := range in {
		if f == nil {
			continue
		}
		out = append(out, discussions.File{StorageKey: f.GetStorageKey(), ContentType: f.GetContentType()})
	}
	return out
}

func discussionProto(p *discussions.Post) *pb.Discussion {
	if p == nil {
		return nil
	}
	files := make([]*pb.DiscussionFile, 0, len(p.Files))
	for _, f := range p.Files {
		files = append(files, &pb.DiscussionFile{StorageKey: f.StorageKey, ContentType: f.ContentType})
	}
	replies := make([]*pb.DiscussionReply, 0, len(p.Replies))
	for _, r := range p.Replies {
		replies = append(replies, replyProto(r))
	}
	var options []*pb.PollOption
	for _, o := range p.Poll {
		options = append(options, &pb.PollOption{Position: o.Position, Label: o.Label, Votes: o.Votes, Selected: o.Selected})
	}
	return &pb.Discussion{
		Poll:           options,
		PollMultiple:   p.PollMultiple,
		PollVoters:     p.PollVoters,
		PublicId:       p.PublicID,
		Body:           p.Body,
		Status:         p.Status,
		AuthorUsername: p.AuthorUsername,
		AuthorGone:     p.AuthorGone,
		GroupSlug:      p.GroupSlug,
		Audience:       p.Audience,
		ReplyCount:     p.ReplyCount,
		LikeCount:      p.LikeCount,
		Liked:          p.Liked,
		CreatedAt:      timestamppb.New(p.CreatedAt),
		EditedUntil:    timestamppb.New(p.EditedUntil),
		Files:          files,
		Replies:        replies,
	}
}

func replyProto(r discussions.Reply) *pb.DiscussionReply {
	return &pb.DiscussionReply{
		PublicId:       r.PublicID,
		ParentPublicId: r.ParentPublicID,
		Body:           r.Body,
		Status:         r.Status,
		AuthorUsername: r.AuthorUsername,
		AuthorGone:     r.AuthorGone,
		CreatedAt:      timestamppb.New(r.CreatedAt),
	}
}

// PublicDiscussionCatalog has no caller identity and cannot widen its audience.
func (s *DiscussionService) PublicDiscussionCatalog(ctx context.Context, req *pb.PublicDiscussionCatalogReq) (*pb.PublicDiscussionCatalogResp, error) {
	ids, next, err := s.db.ListPublicDiscussionIDs(ctx, req.GetBeforeId())
	if err != nil {
		return nil, err
	}
	return &pb.PublicDiscussionCatalogResp{DiscussionIds: ids, NextCursor: next}, nil
}
func (s *DiscussionService) VoteDiscussion(ctx context.Context, req *pb.VoteDiscussionReq) (*pb.DiscussionResp, error) {
	positions := req.GetPositions()
	if req.GetPosition() != 0 {
		if len(positions) > 0 {
			return nil, status.Error(codes.InvalidArgument, "Send one ballot.")
		}
		positions = []int32{req.GetPosition()}
	}
	post, err := s.db.VoteDiscussion(ctx, req.GetAccountId(), req.GetPublicId(), positions)
	if err != nil {
		return nil, err
	}
	return &pb.DiscussionResp{Discussion: discussionProto(post)}, nil
}

func (s *DiscussionService) DiscussionSummary(ctx context.Context, req *pb.DiscussionActionReq) (*pb.DiscussionResp, error) {
	p, err := s.db.DiscussionSummary(ctx, req.GetAccountId(), req.GetPublicId())
	if err != nil {
		return nil, err
	}
	return &pb.DiscussionResp{Discussion: &pb.Discussion{PublicId: p.PublicID, Status: p.Status, Audience: p.Audience, ReplyCount: p.ReplyCount, LikeCount: p.LikeCount}}, nil
}
