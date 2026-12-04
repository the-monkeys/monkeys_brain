package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/moderation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// GetPublicCatalog uses one metadata RPC per bounded request. Older backends
// cannot accidentally substitute their unbounded legacy feed for this contract.
func (asc *BlogServiceClient) GetPublicCatalog(c *gin.Context) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid public catalog query"})
		return
	}
	request, err := publiccatalog.ParseQuery(query)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid public catalog query"})
		return
	}
	unavailable := func() { c.JSON(http.StatusServiceUnavailable, gin.H{"message": "public catalog unavailable"}) }
	value, _ := c.Get(moderation.PublicCatalogFilterKey)
	filter, ok := value.(moderation.PublicCatalogFilter)
	if !ok || filter == nil || asc.Client == nil {
		unavailable()
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), publiccatalog.QueryTimeout)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	options, _ := json.Marshal(request)
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(publiccatalog.MetadataKey, string(options))
	ctx = metadata.NewOutgoingContext(ctx, md)
	stream, err := asc.Client.GetBlogsMetadata(ctx, &pb.BlogListReq{}, grpc.MaxCallRecvMsgSize(publiccatalog.MaxResponseBytes+1024))
	if err != nil {
		unavailable()
		return
	}
	message, err := stream.Recv()
	if err != nil || message == nil || len(message.Value) > publiccatalog.MaxResponseBytes {
		unavailable()
		return
	}
	if _, err = stream.Recv(); err != io.EOF || ctx.Err() != nil {
		unavailable()
		return
	}
	decode := func(target any) error {
		decoder := json.NewDecoder(bytes.NewReader(rewriteV1StorageURLs(message.Value)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(target); err != nil {
			return err
		}
		if decoder.Decode(new(any)) != io.EOF {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	if request.Partitions {
		var manifest publiccatalog.Manifest
		if decode(&manifest) != nil || manifest.Version != publiccatalog.Version || manifest.Partitions == nil || len(manifest.Partitions) > publiccatalog.ManifestSize {
			unavailable()
			return
		}
		previous := int64(-1)
		if request.AfterPartition != "" {
			previous, _ = publiccatalog.PartitionNumber(request.AfterPartition)
		}
		for _, partition := range manifest.Partitions {
			number, err := publiccatalog.PartitionNumber(partition)
			if err != nil || number <= previous {
				unavailable()
				return
			}
			previous = number
		}
		if manifest.NextPartition != "" && (len(manifest.Partitions) != publiccatalog.ManifestSize || manifest.NextPartition != manifest.Partitions[len(manifest.Partitions)-1]) {
			unavailable()
			return
		}
		if _, _, err := filter(nil, false); err != nil || ctx.Err() != nil {
			unavailable()
			return
		}
		c.JSON(http.StatusOK, manifest)
		return
	}
	var page publiccatalog.Page
	if decode(&page) != nil || page.Version != publiccatalog.Version || page.Blogs == nil || len(page.Blogs) > publiccatalog.PageSize || len(page.RestrictedPostLocations) > 0 || request.BlogID != "" && len(page.Blogs) > 1 {
		unavailable()
		return
	}
	if request.BlogID != "" {
		for _, row := range page.Blogs {
			if row["blog_id"] != request.BlogID {
				unavailable()
				return
			}
		}
	}
	page.Blogs, page.RestrictedPostLocations, err = filter(page.Blogs, request.IncludeRestricted)
	if err != nil || ctx.Err() != nil {
		unavailable()
		return
	}
	c.JSON(http.StatusOK, page)
}
