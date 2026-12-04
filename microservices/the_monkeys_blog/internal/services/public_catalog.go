package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
)

type publicCatalogRegistry interface {
	PublicCatalogPartitions(context.Context, string) (publiccatalog.Manifest, error)
	PublicCatalogIDs(context.Context, publiccatalog.Request) ([]string, error)
}
type publicCatalogReader interface {
	GetPublicCatalogMetadata(context.Context, []string) ([]map[string]any, error)
}

func publicCatalogRequested(ctx context.Context) bool {
	md, _ := metadata.FromIncomingContext(ctx)
	return len(md.Get(publiccatalog.MetadataKey)) > 0
}

// Large sparse registries use a few reads; split only when the registry's
// definition bound is reached. PublicSenses itself resolves all spelling aliases.
func resolveCatalogSenses(ctx context.Context, registry publicSenseRegistry, labels []string) ([]topicsemantics.PublicSense, error) {
	if len(labels) == 0 {
		return nil, nil
	}
	size := len(labels)
	if size > 512 {
		size = 512
	}
	result, err := registry.PublicSenses(ctx, labels[:size])
	if errors.Is(err, topicregistry.ErrLimit) && size > 1 {
		size /= 2
		result, err = resolveCatalogSenses(ctx, registry, labels[:size])
	}
	if err != nil {
		return nil, err
	}
	remaining, err := resolveCatalogSenses(ctx, registry, labels[size:])
	if err != nil {
		return nil, err
	}
	return append(result, remaining...), nil
}

func (blog *BlogService) getPublicCatalog(req *pb.BlogListReq, stream pb.BlogService_GetBlogsMetadataServer) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	values := md.Get(publiccatalog.MetadataKey)
	var request publiccatalog.Request
	invalid := func() error { return status.Error(codes.InvalidArgument, "invalid public catalog request") }
	if len(values) != 1 || len(values[0]) > 4096 || req.AccountId != "" || req.IsDraft || req.IsScheduled || req.GroupSlug != "" || req.IncludeGroupOnly || req.ExcludeGroupOnly || len(req.Tags) > 0 || len(req.BlogIds) > 0 || req.Offset != 0 || req.Limit != 0 {
		return invalid()
	}
	decoder := json.NewDecoder(bytes.NewBufferString(values[0]))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || request.Validate() != nil {
		return invalid()
	}
	registry, ok := blog.topicRegistry.(publicCatalogRegistry)
	unavailable := func() error { return status.Error(codes.Unavailable, "public catalog unavailable") }
	if !ok {
		return unavailable()
	}
	ctx, cancel := context.WithTimeout(stream.Context(), publiccatalog.QueryTimeout)
	defer cancel()
	var response any
	if request.Partitions {
		manifest, err := registry.PublicCatalogPartitions(ctx, request.AfterPartition)
		if err != nil {
			return unavailable()
		}
		response = manifest
	} else {
		ids, err := registry.PublicCatalogIDs(ctx, request)
		if err != nil || len(ids) > publiccatalog.PageSize || request.BlogID != "" && len(ids) > 1 {
			return unavailable()
		}
		page := publiccatalog.Page{Version: publiccatalog.Version, Blogs: []map[string]any{}}
		if len(ids) > 0 {
			reader, ok := blog.osClient.(publicCatalogReader)
			if !ok {
				return unavailable()
			}
			rows, err := reader.GetPublicCatalogMetadata(ctx, ids)
			if err != nil || len(rows) > len(ids) {
				return unavailable()
			}
			wanted, seen := map[string]bool{}, map[string]bool{}
			for _, id := range ids {
				if !publiccatalog.ValidID(id) || wanted[id] {
					return unavailable()
				}
				wanted[id] = true
			}
			labels := []string{}
			labelKeys := map[string]bool{}
			for _, row := range rows {
				id, _ := row["blog_id"].(string)
				if !wanted[id] || seen[id] {
					return unavailable()
				}
				seen[id] = true
				senses, _ := row["topic_senses"].([]topicsemantics.PublicSense)
				for _, sense := range senses {
					key := canonicalSenseKey(topicsemantics.PublicSense{TopicLabel: sense.TopicLabel})
					if !labelKeys[key] {
						labels = append(labels, sense.TopicLabel)
						labelKeys[key] = true
					}
				}
			}
			// Resolve every spelling-equivalent identity together, in bounded groups.
			// A large partition must not silently lose definitions at the registry cap.
			active, err := resolveCatalogSenses(ctx, blog.topicRegistry, labels)
			if err != nil {
				return unavailable()
			}
			semanticPage := topicfeed.Page{Blogs: rows}
			canonicalTopicSenses(&semanticPage, active, topicfeed.Request{})
			page.Blogs = semanticPage.Blogs
			if page.Blogs == nil {
				page.Blogs = []map[string]any{}
			}
		}
		response = page
	}
	if ctx.Err() != nil {
		return unavailable()
	}
	body, err := json.Marshal(response)
	if err != nil || len(body) > publiccatalog.MaxResponseBytes {
		return unavailable()
	}
	return stream.Send(&anypb.Any{Value: body})
}
