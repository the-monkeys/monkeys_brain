package services

import (
	"context"
	"encoding/json"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
)

type topicPageReader interface {
	GetTopicPage(context.Context, topicfeed.Request, int) (topicfeed.Page, error)
}

func topicPageRequested(ctx context.Context) bool {
	md, _ := metadata.FromIncomingContext(ctx)
	return len(md.Get(topicfeed.MetadataKey)) > 0
}

func (blog *BlogService) getTopicPage(req *pb.BlogListReq, stream pb.BlogService_GetBlogsMetadataServer) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	values := md.Get(topicfeed.MetadataKey)
	var request topicfeed.Request
	if len(values) != 1 || len(values[0]) > 4096 || json.Unmarshal([]byte(values[0]), &request) != nil || req.Limit < 1 || req.Limit > topicfeed.PageSize || req.Offset != 0 || req.AccountId != "" || req.IsDraft || req.IsScheduled || req.IncludeGroupOnly || req.GroupSlug != "" || len(req.BlogIds) > 0 {
		return status.Error(codes.InvalidArgument, "invalid topic page request")
	}
	request.Tags = req.Tags
	if request.Validate() != nil {
		return status.Error(codes.InvalidArgument, "invalid topic page filters")
	}
	reader, ok := blog.osClient.(topicPageReader)
	if !ok {
		return status.Error(codes.Unavailable, "topic pagination unavailable")
	}
	page, err := reader.GetTopicPage(stream.Context(), request, int(req.Limit))
	if err != nil {
		if blog.logger != nil {
			blog.logger.Warnw("topic pagination unavailable", "reason", err.Error())
		}
		if stream.Context().Err() != nil {
			return status.FromContextError(stream.Context().Err()).Err()
		}
		return status.Error(codes.Unavailable, "topic page unavailable")
	}
	body, err := json.Marshal(page)
	if err != nil {
		return status.Error(codes.Internal, "cannot encode topic page")
	}
	return stream.Send(&anypb.Any{Value: body})
}
