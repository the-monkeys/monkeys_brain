package groups

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	moderationpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/moderation"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type organizationClientStub struct {
	pb.GroupServiceClient
	create *pb.CreateGroupReq
	detail *pb.GetGroupReq
	list   *pb.ListGroupsReq
	mine   *pb.ListGroupsReq
	err    error
}

func (s *organizationClientStub) CreateOrganization(_ context.Context, r *pb.CreateGroupReq, _ ...grpc.CallOption) (*pb.GroupResp, error) {
	s.create = r
	return &pb.GroupResp{Group: &pb.Group{Slug: "college-a", OrganizerAccountId: r.AccountId, Status: "draft"}}, s.err
}
func (s *organizationClientStub) GetOrganization(_ context.Context, r *pb.GetGroupReq, _ ...grpc.CallOption) (*pb.GroupResp, error) {
	s.detail = r
	return &pb.GroupResp{Group: &pb.Group{Slug: r.Slug, Name: "secret organization", LogoImage: "secret.jpg"}}, s.err
}
func (s *organizationClientStub) ListOrganizations(_ context.Context, r *pb.ListGroupsReq, _ ...grpc.CallOption) (*pb.ListGroupsResp, error) {
	s.list = r
	return &pb.ListGroupsResp{}, s.err
}
func (s *organizationClientStub) GetUserOrganizations(_ context.Context, r *pb.ListGroupsReq, _ ...grpc.CallOption) (*pb.ListGroupsResp, error) {
	s.mine = r
	return &pb.ListGroupsResp{}, s.err
}

func organizationRouter(t *testing.T, s *organizationClientStub) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	optional := func(c *gin.Context) {
		if id := c.GetHeader("X-Test-Account"); id != "" {
			c.Set("accountId", id)
		}
		c.Next()
	}
	required := func(c *gin.Context) {
		optional(c)
		if accountID(c) == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}
	// Real middleware aborts before the handler. Keep the test double equivalent.
	required = func(c *gin.Context) {
		id := c.GetHeader("X-Test-Account")
		if id == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set("accountId", id)
		c.Next()
	}
	registerOrganizationRouter(r, &GroupServiceClient{Client: s, log: zap.NewNop().Sugar()}, optional, required)
	return r
}
func orgRequest(r http.Handler, method, path, body, actor string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Account", actor)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestOrganizationCreationUsesAuthenticatedIdentity(t *testing.T) {
	stub := &organizationClientStub{}
	r := organizationRouter(t, stub)
	w := orgRequest(r, "POST", "/api/v1/organizations", `{"name":"College","visibility":"private","account_id":"someone-else","logo_image":"logo.png"}`, "owner-id")
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if stub.create == nil || stub.create.AccountId != "owner-id" || stub.create.LogoImage != "logo.png" || stub.create.Visibility != "private" {
		t.Fatalf("wrong request %v", stub.create)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["organization"] == nil || body["group"] != nil {
		t.Fatalf("wrong shape %s", w.Body)
	}
}
func TestOrganizationWritesAndMineRequireLogin(t *testing.T) {
	for _, request := range []struct{ method, path string }{{"POST", "/api/v1/organizations"}, {"GET", "/api/v1/organizations/mine"}} {
		stub := &organizationClientStub{}
		w := orgRequest(organizationRouter(t, stub), request.method, request.path, `{"name":"College","visibility":"private"}`, "")
		if w.Code != http.StatusUnauthorized || stub.create != nil || stub.mine != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}
func TestOrganizationValidationDoesNotCallService(t *testing.T) {
	for _, payload := range []string{`{`, `{"visibility":"private"}`, `{"name":"College","visibility":"invalid"}`, `{"name":"College"}`} {
		stub := &organizationClientStub{}
		w := orgRequest(organizationRouter(t, stub), "POST", "/api/v1/organizations", payload, "owner")
		if w.Code != http.StatusBadRequest || stub.create != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}
func TestOrganizationReadsAreNotSharedCached(t *testing.T) {
	for _, path := range []string{"/api/v1/organizations", "/api/v1/organizations/mine", "/api/v1/organizations/college-a"} {
		stub := &organizationClientStub{}
		w := orgRequest(organizationRouter(t, stub), "GET", path, "", "member")
		if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%d %s %v", w.Code, w.Body, w.Header())
		}
	}
}
func TestOrganizationMineIgnoresSpoofedUserAndClampsPage(t *testing.T) {
	stub := &organizationClientStub{}
	w := orgRequest(organizationRouter(t, stub), "GET", "/api/v1/organizations/mine?username=other&account_id=other&limit=999&offset=-8", "", "self")
	if w.Code != http.StatusOK || stub.mine == nil || stub.mine.AccountId != "self" || stub.mine.Username != "" || stub.mine.Limit != 20 || stub.mine.Offset != 0 {
		t.Fatalf("%d %+v", w.Code, stub.mine)
	}
}
func TestOrganizationPublicListCannotRequestDrafts(t *testing.T) {
	stub := &organizationClientStub{}
	w := orgRequest(organizationRouter(t, stub), "GET", "/api/v1/organizations?status=draft&q=College&limit=5&offset=2", "", "")
	if w.Code != http.StatusOK || stub.list.Status != "published" || stub.list.Query != "College" || stub.list.Limit != 5 || stub.list.Offset != 2 {
		t.Fatalf("%d %+v", w.Code, stub.list)
	}
	if !strings.Contains(w.Body.String(), `"organizations":[]`) {
		t.Fatalf("empty list is not []: %s", w.Body)
	}
}
func TestOrganizationOlderServiceReturnsUnavailable(t *testing.T) {
	stub := &organizationClientStub{err: status.Error(codes.Unimplemented, "unknown method")}
	w := orgRequest(organizationRouter(t, stub), "POST", "/api/v1/organizations", `{"name":"College","visibility":"private"}`, "owner")
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "unknown method") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
func TestOrganizationInternalErrorDoesNotLeakDetails(t *testing.T) {
	stub := &organizationClientStub{err: status.Error(codes.Internal, "postgres secret")}
	w := orgRequest(organizationRouter(t, stub), "GET", "/api/v1/organizations/college-a", "", "")
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "postgres secret") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

type organizationPolicyStub struct {
	moderationpb.ModerationServiceClient
	calls int
}

func (p *organizationPolicyStub) Check(_ context.Context, r *moderationpb.CheckRequest, _ ...grpc.CallOption) (*moderationpb.CheckResponse, error) {
	p.calls++
	response := &moderationpb.CheckResponse{}
	for _, target := range r.Targets {
		if target.Kind != "group" {
			return nil, status.Error(codes.InvalidArgument, "organization must use backing group policy")
		}
		response.Items = append(response.Items, &moderationpb.Access{Target: target, IsNsfw: true, Reason: "login_required"})
	}
	return response, nil
}
func TestOrganizationRoutesPassThroughGlobalContentPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	policy := &organizationPolicyStub{}
	router.Use(moderation.New(policy).Middleware(nil))
	optional := func(c *gin.Context) { c.Next() }
	required := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	registerOrganizationRouter(router, &GroupServiceClient{Client: &organizationClientStub{}, log: zap.NewNop().Sugar()}, optional, required)
	w := orgRequest(router, "GET", "/api/v1/organizations/restricted", "", "")
	if w.Code != 200 || policy.calls != 1 || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), `"is_nsfw":true`) {
		t.Fatalf("content policy bypass: %d %s calls=%d", w.Code, w.Body, policy.calls)
	}
}
