package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	activitypb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/activity"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"github.com/the-monkeys/the_monkeys/common/audience"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/rabbitmq"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/database"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/models"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/seo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

type BlogService struct {
	topicRegistry publicSenseRegistry
	osClient      database.ElasticsearchStorage
	seoManager    seo.SEOManager
	logger        *zap.SugaredLogger
	config        *config.Config
	qConn         *rabbitmq.ConnManager
	pb.UnimplementedBlogServiceServer
}

func NewBlogService(client database.ElasticsearchStorage, seoManager seo.SEOManager, logger *zap.SugaredLogger, config *config.Config, qConn *rabbitmq.ConnManager) *BlogService {
	return &BlogService{
		osClient:   client,
		seoManager: seoManager,
		logger:     logger,
		config:     config,
		qConn:      qConn,
	}
}

// Helper method to generate session ID
func (blog *BlogService) generateSessionID() string {
	return fmt.Sprintf("session_%d_%s", time.Now().UnixNano(), generateGUID()[:8])
}

// Helper method to generate correlation ID for AI analysis tracking
func (blog *BlogService) generateCorrelationID() string {
	return fmt.Sprintf("blog-analysis-%d-%s", time.Now().UnixNano(), generateGUID()[:8])
}

// Helper method to generate GUID (simple version)
func generateGUID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// Helper method to extract UTM parameters from referrer URL
func (blog *BlogService) extractUTMFromReferrer(referrer, utmParam string) string {
	if referrer == "" {
		return ""
	}

	// Simple URL parameter extraction
	paramPrefix := utmParam + "="
	if idx := strings.Index(referrer, paramPrefix); idx != -1 {
		start := idx + len(paramPrefix)
		end := strings.IndexAny(referrer[start:], "&# ")
		if end == -1 {
			return referrer[start:]
		}
		return referrer[start : start+end]
	}
	return ""
}

// Legacy RPC clients supplied these fields separately. New clients pass the
// generated message directly, without allocating another copy of every field.
type legacyClient interface {
	GetSessionId() string
	GetIp() string
	GetUserAgent() string
	GetReferrer() string
	GetClient() string
	GetPlatform() pb.Platform
}

func (blog *BlogService) extractClientInfo(req any) *pb.ClientInfo {
	current, ok := req.(interface{ GetClientInfo() *pb.ClientInfo })
	if !ok {
		return &pb.ClientInfo{SessionId: blog.generateSessionID()}
	}
	if v := current.GetClientInfo(); v != nil {
		return v
	}
	var sessionID, ipAddress, userAgent, referrer, client string
	var platform pb.Platform
	if r, ok := req.(legacyClient); ok {
		sessionID, ipAddress, userAgent = r.GetSessionId(), r.GetIp(), r.GetUserAgent()
		referrer, platform, client = r.GetReferrer(), r.GetPlatform(), r.GetClient()
	}
	// Extract what we can from UserAgent and other available fields
	var isBot bool
	var browserEngine, acceptLanguage string
	var isSecureContext, jsEnabled bool
	var trustScore float64

	if userAgent != "" {
		userAgentLower := strings.ToLower(userAgent)

		// Detect if it's a bot
		isBot = strings.Contains(userAgentLower, "bot") ||
			strings.Contains(userAgentLower, "crawler") ||
			strings.Contains(userAgentLower, "spider") ||
			strings.Contains(userAgentLower, "scraper")

		// Extract browser engine from user agent
		if strings.Contains(userAgentLower, "webkit") {
			browserEngine = "WebKit"
		} else if strings.Contains(userAgentLower, "gecko") {
			browserEngine = "Gecko"
		} else if strings.Contains(userAgentLower, "trident") {
			browserEngine = "Trident"
		} else if strings.Contains(userAgentLower, "edg") {
			browserEngine = "EdgeHTML"
		}

		// Assume JavaScript is enabled for web browsers (not for bots/API clients)
		jsEnabled = !isBot && (platform == pb.Platform_PLATFORM_WEB ||
			platform == pb.Platform_PLATFORM_MOBILE ||
			platform == pb.Platform_PLATFORM_TABLET)

		// Basic trust score calculation
		trustScore = 0.5 // Base score
		if isBot {
			trustScore = 0.2
		} else if platform == pb.Platform_PLATFORM_API {
			trustScore = 0.7
		} else {
			trustScore = 0.8
		}
	}

	// Detect secure context from referrer or assume HTTPS for modern browsers
	if referrer != "" {
		isSecureContext = strings.HasPrefix(strings.ToLower(referrer), "https://")
	} else {
		isSecureContext = true // Assume secure context by default
	}

	// Extract language from user agent if possible
	var languages []string
	if userAgent != "" && strings.Contains(userAgent, "en-") {
		acceptLanguage = "en-US,en;q=0.9"
		languages = []string{"en-US", "en"}
	} else if userAgent != "" {
		acceptLanguage = "en-US,en;q=0.9" // Default fallback
		languages = []string{"en-US"}
	}

	// Create comprehensive structure with available individual field data and intelligent defaults
	return &pb.ClientInfo{
		// Basic client information (available from individual fields)
		IpAddress: ipAddress,
		Client:    client,
		SessionId: sessionID,
		UserAgent: userAgent,
		Referrer:  referrer,
		Platform:  platform,

		// Enhanced fields (intelligent extraction from available data)
		AcceptLanguage:   acceptLanguage,
		AcceptEncoding:   "gzip, deflate, br", // Common default
		Dnt:              "0",                 // Default: tracking allowed
		Timezone:         "UTC",               // Default timezone
		ScreenResolution: "",                  // Cannot determine from server-side
		ColorDepth:       "24",                // Common default
		DeviceMemory:     "",                  // Cannot determine from server-side
		Languages:        languages,

		// Location & Geographic hints (can be enhanced with GeoIP later)
		Country:        "",       // TODO: Add GeoIP lookup for country detection
		TimezoneOffset: "+00:00", // UTC default

		// Marketing & UTM tracking (extract from referrer if possible)
		UtmSource:   blog.extractUTMFromReferrer(referrer, "utm_source"),
		UtmMedium:   blog.extractUTMFromReferrer(referrer, "utm_medium"),
		UtmCampaign: blog.extractUTMFromReferrer(referrer, "utm_campaign"),
		UtmContent:  blog.extractUTMFromReferrer(referrer, "utm_content"),
		UtmTerm:     blog.extractUTMFromReferrer(referrer, "utm_term"),

		// Behavioral indicators (intelligent calculation)
		IsBot:        isBot,
		TrustScore:   trustScore,
		RequestCount: 1, // First request in this context

		// Technical environment (intelligent detection)
		IsSecureContext:   isSecureContext,
		ConnectionType:    "", // Cannot determine from server-side
		BrowserEngine:     browserEngine,
		JavascriptEnabled: jsEnabled,

		// Timestamps
		FirstSeen:   time.Now().Format(time.RFC3339),
		LastSeen:    time.Now().Format(time.RFC3339),
		CollectedAt: time.Now().Format(time.RFC3339),
	}
}

func (blog *BlogService) trackBlogActivity(accountId, action, resource, resourceId string, req any) {
	clientInfo := blog.extractClientInfo(req)
	activityClientInfo := activity.Client(clientInfo, clientInfo.Platform.String(), activitypb.ActivityCategory_CATEGORY_CONTENT)
	if activityClientInfo.XSessionId == "" {
		activityClientInfo.XSessionId = blog.generateSessionID()
	}
	// Create enhanced activity tracking request with comprehensive client data
	activityReq := &activitypb.TrackActivityRequest{
		UserId:     accountId,
		AccountId:  accountId,
		SessionId:  activityClientInfo.XSessionId,
		Category:   activitypb.ActivityCategory_CATEGORY_CONTENT,
		Action:     action,
		Resource:   resource,
		ResourceId: resourceId,
		ClientInfo: activityClientInfo,
		Success:    true,
		DurationMs: clientInfo.DurationMs,
	}

	if action == constants.READ_BLOG || action == "read_duration" {
		// Article diagnostics are optional. Preserve an omitted platform instead
		// of using the legacy user-agent fallback for other actions.
		if clientInfo.Platform == pb.Platform_PLATFORM_UNSPECIFIED {
			activityClientInfo.Platform = activitypb.Platform_PLATFORM_UNSPECIFIED
		}
		activityClientInfo.Os, activityClientInfo.OsVersion = analytics.SplitVersion(clientInfo.Os)
		activityClientInfo.Browser, activityClientInfo.BrowserVersion = analytics.SplitVersion(clientInfo.Browser)
	}

	// Enhanced: Fetch and include detailed metadata for recommendation engine
	var metadata map[string]interface{}

	if resource == "blog" && resourceId != "" && action != constants.READ_BLOG && action != "read_duration" {
		// Fetch comprehensive blog metadata
		metadata = blog.fetchBlogMetadataForActivity(context.Background(), resourceId)
	} else if resource == "search" && resourceId != "" {
		// Create search context metadata
		metadata = map[string]interface{}{
			"search_query":       resourceId,
			"search_terms":       strings.Fields(resourceId),
			"search_type":        "blog_search",
			"metadata_source":    "search_context",
			"metadata_timestamp": time.Now().UTC().Format(time.RFC3339),
		}

		// Add search-specific context from request
		if searchReq, ok := req.(*pb.SearchReq); ok {
			if len(searchReq.Tags) > 0 {
				metadata["search_tags"] = searchReq.Tags
			}
			metadata["search_limit"] = searchReq.Limit
			metadata["search_offset"] = searchReq.Offset
		}
	}

	// Convert metadata to protobuf Struct if available
	if metadata != nil {
		if metadataStruct, err := structpb.NewStruct(metadata); err == nil {
			activityReq.Metadata = metadataStruct
		} else {
			blog.logger.Warnf("failed to convert metadata to struct: %v", err)
		}
	}

	// Send activity tracking message
	activity.Send(blog.qConn, blog.config.RabbitMQ.Exchange, blog.logger, activityReq)
}

// Helper method to fetch comprehensive blog metadata for activity tracking
func (blog *BlogService) fetchBlogMetadataForActivity(ctx context.Context, blogId string) map[string]interface{} {
	defer func() {
		if r := recover(); r != nil {
			blog.logger.Errorf("recovered from panic in fetchBlogMetadataForActivity: %v", r)
		}
	}()

	// Fetch blog data from Elasticsearch
	blogData, err := blog.osClient.GetBlogByBlogId(ctx, blogId, false) // Published blogs
	if err != nil {
		// Try draft blogs if published blog not found
		blogData, err = blog.osClient.GetBlogByBlogId(ctx, blogId, true)
		if err != nil {
			// Try draft blogs if published blog not found
			blogData, err = blog.osClient.GetBlogByBlogId(ctx, blogId, true)
		}
		if err != nil {
			blog.logger.Warnf("could not fetch blog metadata for activity tracking, blogId: %s, error: %v", blogId, err)
			return nil
		}
	}

	// Extract key metadata for recommendation engine
	metadata := make(map[string]interface{})

	// Blog identification and ownership
	if blogId, ok := blogData["blog_id"].(string); ok {
		metadata["blog_id"] = blogId
	}
	if ownerAccountId, ok := blogData["owner_account_id"].(string); ok {
		metadata["blog_author_id"] = ownerAccountId
	}

	// Blog content metadata
	if title, ok := blogData["title"].(string); ok {
		metadata["blog_title"] = title
	}
	if category, ok := blogData["category"].(string); ok {
		metadata["blog_category"] = category
	}

	// Blog tags for content-based recommendations
	if tags, ok := blogData["tags"].([]interface{}); ok {
		metadata["blog_tags"] = tags
	} else if tags, ok := blogData["tags"].([]string); ok {
		interfaceTags := make([]interface{}, len(tags))
		for i, v := range tags {
			interfaceTags[i] = v
		}
		metadata["blog_tags"] = interfaceTags
	}

	// Temporal metadata
	if publishedTime, ok := blogData["published_time"].(string); ok {
		metadata["blog_published_time"] = publishedTime
	}
	if createdTime, ok := blogData["created_time"].(string); ok {
		metadata["blog_created_time"] = createdTime
	}

	// Content type and structure
	if contentType, ok := blogData["content_type"].(string); ok {
		metadata["blog_content_type"] = contentType
	}

	// Blog status and metrics
	if isDraft, ok := blogData["is_draft"].(bool); ok {
		metadata["blog_is_draft"] = isDraft
	}
	if isArchive, ok := blogData["is_archive"].(bool); ok {
		metadata["blog_is_archive"] = isArchive
	}

	// Author information for collaborative filtering
	if authorList, ok := blogData["author_list"].([]interface{}); ok {
		metadata["blog_authors"] = authorList
	} else if authorList, ok := blogData["author_list"].([]string); ok {
		interfaceAuthors := make([]interface{}, len(authorList))
		for i, v := range authorList {
			interfaceAuthors[i] = v
		}
		metadata["blog_authors"] = interfaceAuthors
	}

	// Add source and confidence for data quality
	metadata["metadata_source"] = "elasticsearch"
	metadata["metadata_timestamp"] = time.Now().UTC().Format(time.RFC3339)

	blog.logger.Debugf("fetched blog metadata for activity tracking: blogId=%s, metadata=%v", blogId, metadata)
	return metadata
}

func (blog *BlogService) DraftBlog(ctx context.Context, req *pb.DraftBlogRequest) (*pb.BlogResponse, error) {
	blog.logger.Debugw("draft blog", "blog_id", req.BlogId, "owner", req.OwnerAccountId)
	req.IsDraft = true

	exists, _, _ := blog.osClient.DoesBlogExist(ctx, req.BlogId)
	if exists {
		blog.logger.Infof("updating the blog with id: %s", req.BlogId)
		// owner, _, err := blog.osClient.GetBlogDetailsById(ctx, req.BlogId)
		// if err != nil {
		// 	blog.logger.Errorf("cannot find the blog with id: %s, error: %v", req.BlogId, err)
		// 	return nil, status.Errorf(codes.NotFound, "cannot find the blog with id")
		// }

		// if req.OwnerAccountId != owner {
		// 	blog.logger.Errorf("user %s is trying to take the ownership of the content, original owner is: %s", req.OwnerAccountId, owner)
		// 	return nil, status.Errorf(codes.Unauthenticated, "you don't have permission to change the owner id")
		// }
	} else {
		blog.logger.Infof("creating the blog with id: %s for author: %s", req.BlogId, req.OwnerAccountId)
		bx, err := json.Marshal(models.InterServiceMessage{
			AccountId:  req.OwnerAccountId,
			BlogId:     req.BlogId,
			Action:     constants.BLOG_CREATE,
			BlogStatus: constants.BlogStatusDraft,
			IpAddress:  req.Ip,
			Client:     req.Client,
		})

		if err != nil {
			blog.logger.Errorf("cannot marshal the message for blog: %s, error: %v", req.BlogId, err)
			return nil, status.Errorf(codes.Internal, "Something went wrong while drafting a blog")
		}

		if len(req.Tags) == 0 {
			req.Tags = []string{"untagged"}
		}
		// fmt.Printf("bx: %v\n", string(bx))
		go func() {
			blog.logger.Debugw("DraftBlog: publishing blog_create to RabbitMQ",
				"blog_id", req.BlogId,
				"owner", req.OwnerAccountId,
				"exchange", blog.config.RabbitMQ.Exchange,
				"routing_key", blog.config.RabbitMQ.RoutingKeys[1],
				"message_size", len(bx),
			)
			err := blog.qConn.PublishReliable(blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], bx, blog.config.RabbitMQ.MaxRetries)
			if err != nil {
				blog.logger.Errorf("failed to reliably publish blog create message to RabbitMQ: blog_id=%s, owner=%s, exchange=%s, routing_key=%s, error=%v",
					req.BlogId, req.OwnerAccountId, blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], err)
			} else {
				blog.logger.Infow("DraftBlog: blog_create message published to RabbitMQ",
					"blog_id", req.BlogId,
					"owner", req.OwnerAccountId,
				)
			}
		}()
	}

	_, err := blog.osClient.DraftABlog(ctx, req)
	if err != nil {
		blog.logger.Errorf("cannot store draft into opensearch: %v", err)
		return nil, err
	}

	// Track blog activity
	action := "create_draft"
	if exists {
		action = "update_draft"
	}
	blog.trackBlogActivity(req.OwnerAccountId, action, "blog", req.BlogId, req)

	return &pb.BlogResponse{
		Blog: req.Blog,
	}, nil
}

func (blog *BlogService) CheckIfBlogsExist(ctx context.Context, req *pb.BlogByIdReq) (*pb.BlogExistsRes, error) {
	exists, blogInfo, err := blog.osClient.DoesBlogExist(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("cannot find the blog with id: %s, error: %v", req.BlogId, err)
		return nil, status.Errorf(codes.NotFound, "cannot find the blog with id")
	}

	// If the blog doesn't exist, blogInfo is nil — return early to avoid
	// a nil map access on is_draft.
	if !exists {
		return &pb.BlogExistsRes{
			BlogExists: false,
			IsDraft:    true,
		}, nil
	}

	// Handle is_draft being bool, string, or missing (old docs may have
	// inconsistent types depending on which code path created them).
	isDraft := true
	if blogInfo != nil {
		switch v := blogInfo["is_draft"].(type) {
		case bool:
			isDraft = v
		case string:
			isDraft = v != "false" && v != "False"
		default:
			// Field missing or unexpected type — default to draft
			blog.logger.Warnw("is_draft field missing or unexpected type, defaulting to draft",
				"blog_id", req.BlogId,
				"type", fmt.Sprintf("%T", blogInfo["is_draft"]),
				"value", blogInfo["is_draft"])
		}
	}

	return &pb.BlogExistsRes{
		BlogExists: exists,
		IsDraft:    isDraft,
	}, nil
}

func (blog *BlogService) GetDraftBlogsByAccId(ctx context.Context, req *pb.BlogByIdReq) (*pb.GetDraftBlogsRes, error) {
	blog.logger.Debugw("get draft blogs", "owner", req.OwnerAccountId)
	if req.OwnerAccountId == "" {
		blog.logger.Error("account id cannot be empty")
		return nil, status.Errorf(codes.InvalidArgument, "Account id cannot be empty")
	}

	res, err := blog.osClient.GetDraftBlogsByOwnerAccountID(ctx, req.OwnerAccountId)
	if err != nil {
		blog.logger.Errorf("error occurred while getting draft blogs for account id: %s, error: %v", req.OwnerAccountId, err)
		return nil, status.Errorf(codes.Internal, "cannot get the draft blogs for account id: %s", req.OwnerAccountId)
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_draft_blogs", "user", req.OwnerAccountId, req)

	return res, nil
}

func (blog *BlogService) GetPublishedBlogsByAccID(ctx context.Context, req *pb.BlogByIdReq) (*pb.GetPublishedBlogsRes, error) {
	blog.logger.Debugw("get published blogs", "owner", req.OwnerAccountId)
	if req.OwnerAccountId == "" {
		blog.logger.Error("account id cannot be empty")
		return nil, status.Errorf(codes.InvalidArgument, "Account id cannot be empty")
	}

	res, err := blog.osClient.GetPublishedBlogsByOwnerAccountID(ctx, req.OwnerAccountId)
	if err != nil {
		blog.logger.Errorf("error occurred while getting published blogs for account id: %s, error: %v", req.OwnerAccountId, err)
		return nil, status.Errorf(codes.Internal, "cannot get the published blogs for account id: %s", req.OwnerAccountId)
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_published_blogs", "user", req.OwnerAccountId, req)

	return res, nil
}

func (blog *BlogService) GetDraftBlogById(ctx context.Context, req *pb.BlogByIdReq) (*pb.BlogByIdRes, error) {
	blog.logger.Debugw("get draft blog", "blog_id", req.BlogId)

	res, err := blog.osClient.GetDraftedBlogByIdAndOwner(ctx, req.BlogId, req.OwnerAccountId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't found the blog with blogId: %s and ownerAccountId: %s", req.BlogId, req.OwnerAccountId)
	}

	// Check if the response is nil, which indicates no blog was found
	if res == nil {
		return nil, status.Errorf(codes.NotFound, "no blog found with blogId: %s and ownerAccountId: %s", req.BlogId, req.OwnerAccountId)
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_draft_blog", "blog", req.BlogId, req)

	return res, nil
}

func (blog *BlogService) GetPublishedBlogByIdAndOwnerId(ctx context.Context, req *pb.BlogByIdReq) (*pb.BlogByIdRes, error) {
	blog.logger.Debugw("get published blog", "blog_id", req.BlogId)

	// Fetch the published blog by blog_id and owner_account_id
	res, err := blog.osClient.GetPublishedBlogByIdAndOwner(ctx, req.BlogId, req.OwnerAccountId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't fetch the blog with blogId: %s and ownerAccountId: %s", req.BlogId, req.OwnerAccountId)
	}

	// Check if the response is nil, which indicates no blog was found
	if res == nil {
		return nil, status.Errorf(codes.NotFound, "no blog found with blogId: %s and ownerAccountId: %s", req.BlogId, req.OwnerAccountId)
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_published_blog", "blog", req.BlogId, req)

	// Return the found blog
	return res, nil
}

func (blog *BlogService) PublishBlog(ctx context.Context, req *pb.PublishBlogReq) (*pb.PublishBlogResp, error) {
	blog.logger.Infof("The user has requested to publish the blog: %s", req.BlogId)

	// Check if the blog exists
	exists, _, err := blog.osClient.DoesBlogExist(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("Error checking blog existence: %v", err)
		return nil, status.Errorf(codes.Internal, "cannot get the blog for id: %s", req.BlogId)
	}

	if !exists {
		blog.logger.Errorf("The blog with ID: %s doesn't exist", req.BlogId)
		return nil, status.Errorf(codes.NotFound, "cannot find the blog for id: %s", req.BlogId)
	}

	_, err = blog.osClient.PublishBlogById(ctx, req.BlogId, database.PublishBlogFields{
		Audience:  req.GetAudience(),
		GroupSlug: req.GetGroupSlug(),
	})
	if err != nil {
		blog.logger.Errorf("Error Publishing the blog: %s, error: %v", req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "cannot find the blog for id: %s", req.BlogId)
	}

	// TODO: Add Tags to the db if not already added

	bx, err := json.Marshal(models.InterServiceMessage{
		AccountId:  req.AccountId,
		BlogId:     req.BlogId,
		Action:     constants.BLOG_PUBLISH,
		BlogStatus: constants.BlogStatusPublished,
		IpAddress:  req.Ip,
		Client:     req.Client,
		Tags:       req.Tags,
		GroupSlug:  req.GetGroupSlug(),
		Audience:   audience.Normalize(req.GetAudience()),
	})

	if err != nil {
		blog.logger.Errorf("failed to marshal message for blog publish: user_id=%s, blog_id=%s, error=%v", req.AccountId, req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "published the blog with some error: %s", req.BlogId)
	}

	go func() {
		// Enqueue publish message to user service asynchronously with publisher confirms
		err := blog.qConn.PublishReliable(blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], bx, blog.config.RabbitMQ.MaxRetries)
		if err != nil {
			blog.logger.Errorf(`failed to reliably publish blog publish message to RabbitMQ: 
			 exchange=%s, routing_key=%s, error=%v`, blog.config.RabbitMQ.Exchange,
				blog.config.RabbitMQ.RoutingKeys[1], err)
		}

	}()

	// Send AI analysis request to AI service queue asynchronously
	go func() {
		aiAnalysisMsg := models.InterServiceMessage{
			AccountId:           req.AccountId,
			BlogId:              req.BlogId,
			Action:              constants.BLOG_AI_ANALYSIS,
			BlogStatus:          constants.BlogStatusPublished,
			IpAddress:           req.Ip,
			Client:              req.Client,
			Tags:                req.Tags,
			AnalysisRequestedAt: time.Now(),
			CorrelationId:       blog.generateCorrelationID(),
			Priority:            "normal",
		}

		aiMsgBytes, err := json.Marshal(aiAnalysisMsg)
		if err != nil {
			blog.logger.Errorf("failed to marshal AI analysis message: blog_id=%s, error=%v",
				req.BlogId, err)
			return
		}

		// Publish to AI service queue with reliable delivery (RoutingKeys[7])
		err = blog.qConn.PublishReliable(
			blog.config.RabbitMQ.Exchange,
			blog.config.RabbitMQ.RoutingKeys[7],
			aiMsgBytes,
			blog.config.RabbitMQ.MaxRetries,
		)

		if err != nil {
			blog.logger.Errorf("failed to publish AI analysis message to RabbitMQ: "+
				"exchange=%s, routing_key=%s, blog_id=%s, error=%v",
				blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[7], req.BlogId, err)
		} else {
			blog.logger.Infof("AI analysis request published: blog_id=%s, correlation_id=%s",
				req.BlogId, aiAnalysisMsg.CorrelationId)
		}
	}()

	go func() {
		if audience.IsGroupOnly(req.GetAudience()) {
			blog.logger.Infof("skipping SEO for group-only blog: %s", req.BlogId)
			return
		}
		// Get the blog slug and do the google search engine optimization
		slug := req.Slug
		if slug == "" {
			blog.logger.Warnf("slug is empty for blog id: %s, generating a new slug", req.BlogId)
			slug = fmt.Sprintf("blog-%s", req.BlogId)
		}

		// A slug looks like: proxmox-virtual-environment-the-practical-guide-for-smart-virtualization-78li3
		// Add https://monkeys.com.co host and append /blog/ with host and then followed by slug
		// The complete slug should look like: https://monkeys.com.co/blog/proxmox-virtual-environment-the-practical-guide-for-smart-virtualization-78li3

		// Call a function to handle SEO asynchronously
		err := blog.seoManager.HandleSEOForBlog(ctx, req.BlogId, slug)
		if err != nil {
			blog.logger.Errorf("failed to handle SEO for blog: user_id=%s, blog_id=%s, error=%v", req.AccountId, req.BlogId, err)
		}

	}()

	// Track blog activity
	blog.trackBlogActivity(req.AccountId, "publish_blog", "blog", req.BlogId, req)

	return &pb.PublishBlogResp{
		Message: fmt.Sprintf("the blog %s has been published!", req.BlogId),
	}, nil
}

func (blog *BlogService) ScheduleBlog(ctx context.Context, req *pb.ScheduleBlogReq) (*pb.ScheduleBlogResp, error) {
	blog.logger.Infof("The user has requested to publish the blog: %s", req.Publish.BlogId)

	// Check if the blog exists
	exists, _, err := blog.osClient.DoesBlogExist(ctx, req.Publish.BlogId)
	if err != nil {
		blog.logger.Errorf("Error checking blog existence: %v", err)
		return nil, status.Errorf(codes.Internal, "cannot get the blog for id: %s", req.Publish.BlogId)
	}

	if !exists {
		blog.logger.Errorf("The blog with ID: %s doesn't exist", req.Publish.BlogId)
		return nil, status.Errorf(codes.NotFound, "cannot find the blog for id: %s", req.Publish.BlogId)
	}

	_, err = blog.osClient.ScheduleBlogById(ctx, database.ScheduleBlogOptions{
		BlogID:       req.Publish.BlogId,
		ScheduleTime: req.ScheduleTime.AsTime(),
		Timezone:     req.Timezone,
		Audience:     req.Publish.GetAudience(),
		GroupSlug:    req.Publish.GetGroupSlug(),
	})
	if err != nil {
		blog.logger.Errorf("Error Publishing the blog: %s, error: %v", req.Publish.BlogId, err)
		return nil, status.Errorf(codes.Internal, "cannot find the blog for id: %s", req.Publish.BlogId)
	}

	bx, err := json.Marshal(models.InterServiceMessage{
		AccountId:    req.Publish.AccountId,
		BlogId:       req.Publish.BlogId,
		Action:       constants.BLOG_SCHEDULE,
		BlogStatus:   constants.BlogStatusScheduled,
		IpAddress:    req.Publish.Ip,
		Client:       req.Publish.Client,
		Tags:         req.Publish.Tags,
		ScheduleTime: req.ScheduleTime.AsTime(),
		Timezone:     req.Timezone,
		GroupSlug:    req.Publish.GetGroupSlug(),
		Audience:     audience.Normalize(req.Publish.GetAudience()),
	})

	if err != nil {
		blog.logger.Errorf("failed to marshal message for blog publish: user_id=%s, blog_id=%s, error=%v", req.Publish.AccountId, req.Publish.BlogId, err)
		return nil, status.Errorf(codes.Internal, "published the blog with some error: %s", req.Publish.BlogId)
	}

	go func() {
		// Enqueue publish message to user service asynchronously with publisher confirms
		err := blog.qConn.PublishReliable(blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], bx, blog.config.RabbitMQ.MaxRetries)
		if err != nil {
			blog.logger.Errorf(`failed to reliably publish blog publish message to RabbitMQ:
			 exchange=%s, routing_key=%s, error=%v`, blog.config.RabbitMQ.Exchange,
				blog.config.RabbitMQ.RoutingKeys[1], err)
		}

	}()

	blog.trackBlogActivity(req.Publish.AccountId, "schedule_blog", "blog", req.Publish.BlogId, req)

	t := req.ScheduleTime.AsTime()

	return &pb.ScheduleBlogResp{
		Message: fmt.Sprintf(
			"the blog %s has been scheduled for %s!",
			req.Publish.BlogId,
			t.Format(time.RFC3339), // or any format you like
		),
	}, nil

}

func (blog *BlogService) MoveBlogToDraftStatus(ctx context.Context, req *pb.BlogReq) (*pb.BlogResp, error) {
	blog.logger.Infof("The user has requested to publish the blog: %s", req.BlogId)

	// TODO: Check if blog exists and published
	exists, _, err := blog.osClient.DoesBlogExist(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("Error checking blog existence: %v", err)
		return nil, status.Errorf(codes.Internal, "cannot get the blog for id: %s", req.BlogId)
	}

	if !exists {
		blog.logger.Errorf("The blog with ID: %s doesn't exist", req.BlogId)
		return nil, status.Errorf(codes.NotFound, "cannot find the blog for id: %s", req.BlogId)
	}

	_, err = blog.osClient.MoveBlogToDraft(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("Error Publishing the blog: %s, error: %v", req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "cannot find the blog for id: %s", req.BlogId)
	}

	bx, err := json.Marshal(models.InterServiceMessage{
		AccountId:  req.AccountId,
		BlogId:     req.BlogId,
		Action:     constants.BLOG_UPDATE,
		BlogStatus: constants.BlogStatusDraft,
		IpAddress:  req.Ip,
		Client:     req.Client,
	})

	if err != nil {
		blog.logger.Errorf("failed to marshal message for blog publish: user_id=%s, blog_id=%s, error=%v", req.AccountId, req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "published the blog with some error: %s", req.BlogId)
	}

	// Enqueue publish message to user service asynchronously with publisher confirms
	go func() {
		err := blog.qConn.PublishReliable(blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], bx, blog.config.RabbitMQ.MaxRetries)
		if err != nil {
			blog.logger.Errorf("failed to reliably publish blog draft message to RabbitMQ: exchange=%s, routing_key=%s, error=%v", blog.config.RabbitMQ.Exchange, blog.config.RabbitMQ.RoutingKeys[1], err)
		}
	}()

	// Track blog activity
	blog.trackBlogActivity(req.AccountId, "move_to_draft", "blog", req.BlogId, req)

	return &pb.BlogResp{
		Message: fmt.Sprintf("the blog %s has been moved to draft.", req.BlogId),
	}, nil
}

// TODO: Fetch a finite no of blogs like 100 latest blogs based on the tag names
func (blog *BlogService) GetPublishedBlogsByTagsName(ctx context.Context, req *pb.GetBlogsByTagsNameReq) (*pb.GetBlogsByTagsNameRes, error) {
	blog.logger.Infof("fetching blogs with the tags: %s", req.TagNames)

	for i := 0; i < len(req.TagNames); i++ {
		req.TagNames[i] = strings.TrimSpace(req.TagNames[i])
	}

	res, err := blog.osClient.GetPublishedBlogByTagsName(ctx, req.TagNames...)
	if err != nil {
		return nil, err
	}

	// Track blog activity (call once after the loop, not inside it)
	blog.trackBlogActivity("", "get_blogs_by_tags", "search", strings.Join(req.TagNames, ","), req)

	return res, nil
}

func (blog *BlogService) GetPublishedBlogById(ctx context.Context, req *pb.BlogByIdReq) (*pb.BlogByIdRes, error) {
	blog.logger.Infof("fetching blog with id: %s", req.BlogId)

	res, err := blog.osClient.GetPublishedBlogById(ctx, req.BlogId)
	if err != nil {
		return nil, err
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_published_blog_by_id", "blog", req.BlogId, req)

	return res, nil
}

func (blog *BlogService) ArchiveBlogById(ctx context.Context, req *pb.ArchiveBlogReq) (*pb.ArchiveBlogResp, error) {
	blog.logger.Infof("Archiving blog %s", req.BlogId)

	exists, _, err := blog.osClient.DoesBlogExist(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("Error checking blog existence: %v", err)
		return nil, status.Errorf(codes.Internal, "failed to check existence for blog with ID: %s", req.BlogId)
	}

	if !exists {
		blog.logger.Errorf("Blog with ID %s does not exist", req.BlogId)
		return nil, status.Errorf(codes.NotFound, "blog with ID %s does not exist", req.BlogId)
	}

	updateResp, err := blog.osClient.AchieveAPublishedBlogById(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("failed to archive the blog with ID: %s, error: %v", req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "failed to archive blog with ID: %s", req.BlogId)
	}

	blog.logger.Infof("Blog with ID: %s archived successfully, status code: %v", req.BlogId, updateResp.StatusCode)

	// Track blog activity
	blog.trackBlogActivity("", "archive_blog", "blog", req.BlogId, req)

	return &pb.ArchiveBlogResp{
		Message: fmt.Sprintf("Blog %s has been archived!", req.BlogId),
	}, nil
}

func (blog *BlogService) GetLatest100Blogs(ctx context.Context, req *pb.GetBlogsByTagsNameReq) (*pb.GetBlogsByTagsNameRes, error) {
	res, err := blog.osClient.GetLast100BlogsLatestFirst(ctx)
	if err != nil {
		return nil, err
	}

	// Track blog activity
	blog.trackBlogActivity("", "get_latest_blogs", "search", "latest_100", req)

	return res, nil
}

// TODO: Incase of blog doesn't exists, do return 404
func (blog *BlogService) DeleteABlogByBlogId(ctx context.Context, req *pb.DeleteBlogReq) (*pb.DeleteBlogResp, error) {
	esResp, err := blog.osClient.DeleteABlogById(ctx, req.BlogId)
	if err != nil {
		blog.logger.Errorf("failed to delete the blog with ID: %s, error: %v", req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "failed to delete the blog with ID: %s", req.BlogId)
	}
	esStatus := http.StatusOK
	if esResp != nil {
		esStatus = esResp.StatusCode
	}
	if !esDeleteOK(esStatus) {
		blog.logger.Errorf("elasticsearch delete rejected blog %s: status %d", req.BlogId, esStatus)
		return nil, status.Errorf(codes.Internal, "failed to delete the blog with ID: %s", req.BlogId)
	}

	bx, err := json.Marshal(models.InterServiceMessage{
		AccountId:  req.OwnerAccountId,
		BlogId:     req.BlogId,
		Action:     constants.BLOG_DELETE,
		BlogStatus: constants.BlogDeleted,
		IpAddress:  req.Ip,
		Client:     req.Client,
	})

	if err != nil {
		blog.logger.Errorf("failed to marshal message for blog publish: user_id=%s, blog_id=%s, error=%v", req.OwnerAccountId, req.BlogId, err)
		return nil, status.Errorf(codes.Internal, "published the blog with some error: %s", req.BlogId)
	}

	usersKey, storageKey, ok := blogDeleteFanOutKeys(blog.config.RabbitMQ.RoutingKeys)
	if !ok {
		blog.logger.Errorf("blog delete: routing keys not configured (need at least 3), blog_id=%s", req.BlogId)
		return nil, status.Errorf(codes.Internal, "failed to delete the blog with ID: %s", req.BlogId)
	}

	exchange := blog.config.RabbitMQ.Exchange
	maxRetries := blog.config.RabbitMQ.MaxRetries

	go func() {
		err := blog.qConn.PublishReliable(exchange, usersKey, bx, maxRetries)
		if err != nil {
			blog.logger.Errorf("failed to reliably publish blog delete to users: exchange=%s, routing_key=%s, error=%v", exchange, usersKey, err)
		}
	}()

	go func() {
		err := blog.qConn.PublishReliable(exchange, storageKey, bx, maxRetries)
		if err != nil {
			blog.logger.Errorf("failed to reliably publish blog delete to storage: exchange=%s, routing_key=%s, error=%v", exchange, storageKey, err)
		}
	}()

	blog.trackBlogActivity(req.OwnerAccountId, "delete_blog", "blog", req.BlogId, req)

	return &pb.DeleteBlogResp{
		Message: fmt.Sprintf("Blog with id %s has been successfully deleted", req.BlogId),
	}, nil
}

func (blog *BlogService) GetDraftBlogByBlogId(ctx context.Context, req *pb.BlogByIdReq) (*pb.BlogByIdRes, error) {
	blog.logger.Infof("fetching blog with id: %s", req.BlogId)

	res, err := blog.osClient.GetDraftBlogByBlogId(ctx, req.BlogId)
	if err != nil {
		return nil, err
	}

	// Track blog activity
	blog.trackBlogActivity(req.OwnerAccountId, "get_draft_blog_by_id", "blog", req.BlogId, req)

	return res, nil
}

func (blog *BlogService) GetAllBlogsByBlogIds(ctc context.Context, req *pb.GetBlogsByBlogIds) (*pb.GetBlogsRes, error) {
	if len(req.BlogIds) == 0 {
		return nil, status.Errorf(codes.InvalidArgument, "blog ids cannot be empty")
	}

	res, err := blog.osClient.GetBlogsByBlogIds(ctc, req.BlogIds)
	if err != nil {
		return nil, err
	}

	// Track blog activity (call once for the batch, not in any loop)
	blog.trackBlogActivity("", "get_blogs_by_ids", "search", strings.Join(req.BlogIds, ","), req)

	return res, nil
}

func (blog *BlogService) TrackInteraction(ctx context.Context, req *pb.TrackInteractionReq) (*pb.TrackInteractionResp, error) {
	blog.logger.Debugf("Tracking interaction: blog_id=%s, type=%s, duration=%d", req.BlogId, req.InteractionType, req.DurationMs)

	if req.BlogId == "" {
		return nil, status.Errorf(codes.InvalidArgument, "blog_id is required")
	}

	// Ensure ClientInfo exists and populate DurationMs from the top-level request field
	if req.ClientInfo == nil {
		req.ClientInfo = &pb.ClientInfo{}
	}
	if req.DurationMs > 0 {
		req.ClientInfo.DurationMs = req.DurationMs
	}

	blog.trackBlogActivity(req.AccountId, req.InteractionType, "blog", req.BlogId, req)

	return &pb.TrackInteractionResp{
		Success: true,
		Message: "Interaction tracked successfully",
	}, nil
}
