package user_service

import (
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
)

func TestAnonymousPeopleSearchProjection(t *testing.T) {
	v, err := json.Marshal(searchUserFields(&pb.User{Username: "reader", FirstName: "Public", Email: "secret@example.invalid"}))
	if err != nil || strings.Contains(string(v), "email") || strings.Contains(string(v), "secret") || !strings.Contains(string(v), "reader") {
		t.Fatal("unexpected public fields")
	}
}
