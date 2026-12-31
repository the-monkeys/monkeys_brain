package database

import (
	"context"

	"github.com/the-monkeys/the_monkeys/common/searchtext"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/discussions"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Profile participation and search are public even when the viewer belongs to a private group.
// Apply the same visibility and author scope to the cursor as to the page.
const publicProfileThread = `p.status = 'visible' AND p.audience = 'public'
 AND (p.group_id IS NULL OR (g.visibility = 'public' AND g.status = 'published'))`

// Keep the anchor and page in the same public scope, including the author
// or literal body filter. NOT MATERIALIZED lets Postgres use the ID index.
const profilePosts = `WITH eligible AS NOT MATERIALIZED (
 SELECT p.id, p.created_at, p.public_id FROM discussion_posts p
 LEFT JOIN groups g ON g.id = p.group_id
 LEFT JOIN user_account ua ON ua.id = p.author_id
 WHERE ` + publicProfileThread + ` AND
 CASE WHEN $3 THEN p.body ILIKE $2 ESCAPE '!' ELSE ua.username = $2 END
) ` + discussionSelectSQL + ` p.id IN (SELECT id FROM eligible)
 AND ($4 = '' OR (p.created_at,p.id) < (SELECT created_at,id FROM eligible WHERE public_id = $4))
 ORDER BY p.created_at DESC,p.id DESC LIMIT $5`

const profileReplies = `WITH eligible AS NOT MATERIALIZED (
 SELECT p.public_id AS thread, p.body AS question, p.created_at AS posted,
 COALESCE(ua.username,'') AS owner, p.author_id IS NULL AS gone, COALESCE(g.slug,'') AS slug,
 r.public_id, r.body, r.created_at, author.username, r.id
 FROM discussion_replies r
 JOIN discussion_posts p ON p.id = r.post_id
 LEFT JOIN groups g ON g.id = p.group_id
 JOIN user_account author ON author.id = r.author_id
 LEFT JOIN user_account ua ON ua.id = p.author_id
 WHERE r.status = 'visible' AND ` + publicProfileThread + ` AND
 CASE WHEN $2 THEN r.body ILIKE $1 ESCAPE '!' ELSE author.username = $1 END
)
 SELECT thread, question, posted, owner, gone, slug, public_id, body, created_at, username
 FROM eligible WHERE $3 = '' OR (created_at,id) < (SELECT created_at,id FROM eligible WHERE public_id = $3)
 ORDER BY created_at DESC,id DESC LIMIT $4`

func (db *discussionDB) listPublicParticipation(ctx context.Context, in discussions.ListInput) ([]*discussions.Post, error) {
	replies := in.ProfileReplies || in.SearchReplies
	value, search := in.ProfileUsername, in.SearchQuery != ""
	if search {
		value = "%" + searchtext.Literal(in.SearchQuery) + "%"
	}
	query := profilePosts
	args := []any{in.AccountID, value, search, in.BeforePublicID, discussionPageSize}
	if replies {
		query, args = profileReplies, args[1:]
	}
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
