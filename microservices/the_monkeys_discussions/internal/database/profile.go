package database

import (
	"context"
	"strconv"

	"github.com/the-monkeys/the_monkeys/common/searchtext"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/discussions"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Profile participation and search are public even when the viewer belongs to a private group.
// Apply the same visibility and author scope to the cursor as to the page.
const publicProfileThread = `p.status = 'visible' AND p.audience = 'public'
 AND (p.group_id IS NULL OR (g.visibility = 'public' AND g.status = 'published'))`

func (db *discussionDB) listPublicParticipation(ctx context.Context, in discussions.ListInput) ([]*discussions.Post, error) {
	// For replies keep one row per reply, including multiple replies on the same thread.
	// Only the thread and that one reply cross the service boundary.
	replies := in.ProfileReplies || in.SearchReplies
	row, filter, value := "p", "ua.username = $2", in.ProfileUsername
	if replies {
		row, filter = "r", "author.username = $1"
	}
	// Reuse the exact same filter inside the cursor subquery. User-supplied
	// percent and underscore characters are literal, never wildcard patterns.
	if in.SearchQuery != "" {
		value = "%" + searchtext.Literal(in.SearchQuery) + "%"
		filter = "p.body ILIKE $2 ESCAPE '!'"
		if replies {
			filter = "r.body ILIKE $1 ESCAPE '!'"
		}
	}
	scope := ` FROM discussion_posts p LEFT JOIN groups g ON g.id = p.group_id
 LEFT JOIN user_account ua ON ua.id = p.author_id WHERE ` + filter + " AND " + publicProfileThread
	query := discussionSelectSQL + publicProfileThread + " AND " + filter
	args := []any{in.AccountID, value}
	if replies {
		scope = ` FROM discussion_replies r
 JOIN discussion_posts p ON p.id = r.post_id
 LEFT JOIN groups g ON g.id = p.group_id
 JOIN user_account author ON author.id = r.author_id
 LEFT JOIN user_account ua ON ua.id = p.author_id
 WHERE ` + filter + " AND r.status = 'visible' AND " + publicProfileThread
		query = `SELECT p.public_id, p.body, p.created_at, COALESCE(ua.username, ''), p.author_id IS NULL,
   COALESCE(g.slug, ''), r.public_id, r.body, r.created_at, author.username` + scope
		args = []any{value}
	}
	if in.BeforePublicID != "" {
		args = append(args, in.BeforePublicID)
		query += " AND (" + row + ".created_at," + row + ".id) < (SELECT " + row + ".created_at," + row + ".id" +
			scope + " AND " + row + ".public_id = $" + strconv.Itoa(len(args)) + ")"
	}
	query += " ORDER BY " + row + ".created_at DESC," + row + ".id DESC LIMIT " + strconv.Itoa(discussionPageSize)
	rows, err := db.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not load discussions")
	}
	defer rows.Close()
	if !replies {
		posts, err := scanPosts(rows, false)
		if err != nil {
			return nil, err
		}
		return posts, loadPolls(ctx, db.db, in.AccountID, posts)
	}
	var posts []*discussions.Post
	for rows.Next() {
		p := &discussions.Post{Status: "visible", Audience: "public"}
		r := discussions.Reply{Status: "visible"}
		if err := rows.Scan(&p.PublicID, &p.Body, &p.CreatedAt, &p.AuthorUsername, &p.AuthorGone, &p.GroupSlug, &r.PublicID, &r.Body, &r.CreatedAt, &r.AuthorUsername); err != nil {
			return nil, status.Error(codes.Internal, "could not load profile reply")
		}
		p.Replies = []discussions.Reply{r}
		posts = append(posts, p)
	}
	if rows.Err() != nil {
		return nil, status.Error(codes.Internal, "could not load profile replies")
	}
	return posts, nil
}
