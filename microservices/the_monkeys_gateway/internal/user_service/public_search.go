package user_service

import pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"

// The shared RPC also serves staff clients. Keep its private fields out of
// both the anonymous response and Redis, even if the RPC grows new fields.
type publicSearchUser struct {
	AccountID string `json:"account_id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Bio       string `json:"bio"`
	AvatarURL string `json:"avatar_url"`
}

func searchUserFields(u *pb.User) publicSearchUser {
	return publicSearchUser{AccountID: u.GetAccountId(), Username: u.GetUsername(), FirstName: u.GetFirstName(), LastName: u.GetLastName(), Bio: u.GetBio(), AvatarURL: u.GetAvatarUrl()}
}
