package database

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/discussions"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

func TestProfileFeedRejectsMixedScopes(t *testing.T) {
	for _, in := range []discussions.ListInput{
		{SearchQuery: " "}, {SearchReplies: true}, {SearchQuery: "x"}, {SearchQuery: "hello", ProfileUsername: "alice"}, {SearchQuery: "hello", GroupSlug: "closed"}, {SearchQuery: "hello", FollowingOnly: true},
		{ProfileReplies: true}, {ProfileUsername: "sam", GroupSlug: "closed"}, {ProfileUsername: "sam", FollowingOnly: true},
	} {
		if _, err := (&discussionDB{}).ListDiscussions(context.Background(), in); status.Code(err) != codes.InvalidArgument {
			t.Fatal(in, err)
		}
	}
}

func TestProfileReplyScopeAndCursor(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	now := time.Now()
	rows := sqlmock.NewRows([]string{"thread", "body", "created", "author", "gone", "group", "reply", "text", "time", "responder"}).
		AddRow("thread", "question", now, "other", false, "", "r2", "newer", now, "sam").
		AddRow("thread", "question", now, "other", false, "", "r1", "older", now, "sam")
	scope := `author.username = \$1 AND r.status = 'visible' AND p.status = 'visible' AND p.audience = 'public'.*g.visibility = 'public' AND g.status = 'published'`
	mock.ExpectQuery(scope+".*"+scope+`.*r.public_id = \$2.*ORDER BY r.created_at DESC,r.id DESC LIMIT 20`).WithArgs("sam", "before").WillReturnRows(rows)
	got, err := (&discussionDB{db: conn}).ListDiscussions(context.Background(), discussions.ListInput{ProfileUsername: "sam", ProfileReplies: true, BeforePublicID: "before", AccountID: "viewer"})
	if e := mock.ExpectationsWereMet(); e != nil {
		t.Fatal(e)
	}
	if err != nil || len(got) != 2 || len(got[0].Replies) != 1 || got[0].Replies[0].AuthorUsername != "sam" || got[1].Replies[0].PublicID != "r1" || got[0].AuthorUsername != "other" {
		t.Fatal(got, err)
	}
}
