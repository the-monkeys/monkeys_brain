package database

import (
	"context"
	"database/sql"

	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_discussions/internal/discussions"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Load only the polls on already authorized, visible posts in one query.
// Return the caller's own selection and totals, never the list of voters.
func loadPolls(ctx context.Context, q querier, account string, posts []*discussions.Post) error {
	var ids []string
	byID := make(map[string]*discussions.Post)
	for _, p := range posts {
		if p.HasPoll && p.Status == "visible" {
			ids = append(ids, p.PublicID)
			byID[p.PublicID] = p
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := q.QueryContext(ctx, `SELECT p.public_id,o.position,o.label,COUNT(v.user_id),
 COALESCE(bool_or(v.user_id=(SELECT id FROM user_account WHERE account_id=$1 AND account_id<>'')),FALSE)
 FROM discussion_posts p JOIN discussion_poll_options o ON o.post_id=p.id
 LEFT JOIN discussion_poll_votes v ON v.post_id=o.post_id AND v.position=o.position
 WHERE p.public_id=ANY($2) AND p.status='visible'
 GROUP BY p.public_id,o.position,o.label ORDER BY p.public_id,o.position`, account, ids)
	if err != nil {
		return status.Error(codes.Internal, "could not load poll options")
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var opt discussions.PollOption
		if err := rows.Scan(&id, &opt.Position, &opt.Label, &opt.Votes, &opt.Selected); err != nil || byID[id] == nil {
			return status.Error(codes.Internal, "invalid poll result")
		}
		byID[id].Poll = append(byID[id].Poll, opt)
	}
	if rows.Err() != nil {
		return status.Error(codes.Internal, "could not read poll results")
	}
	return nil
}

func (db *discussionDB) DiscussionSummary(ctx context.Context, account, id string) (*discussions.Post, error) {
	return loadDiscussion(ctx, db.db, account, id)
}

func (db *discussionDB) VoteDiscussion(ctx context.Context, account, id string, position int32) (*discussions.Post, error) {
	var post *discussions.Post
	err := db.inTx(ctx, func(tx *sql.Tx) error {
		uid, err := resolveAccount(ctx, tx, account)
		if err != nil {
			return err
		}
		post, err = loadDiscussion(ctx, tx, account, id)
		if err != nil {
			return err
		}
		if post.Status != "visible" || !post.HasPoll {
			return status.Error(codes.NotFound, "poll not found")
		}
		if err := requireDiscussionWrite(ctx, tx, account, post); err != nil {
			return err
		}
		var postID int64
		err = tx.QueryRowContext(ctx, `SELECT p.id FROM discussion_posts p JOIN discussion_poll_options o ON o.post_id=p.id
    WHERE p.public_id=$1 AND p.status='visible' AND o.position=$2 FOR SHARE OF p`, id, position).Scan(&postID)
		if err == sql.ErrNoRows {
			return status.Error(codes.InvalidArgument, "Choose an available option.")
		}
		if err != nil {
			return status.Error(codes.Internal, "could not verify poll")
		}
		// A concurrent retry selecting the same option succeeds without a second vote.
		if _, err = tx.ExecContext(ctx, `INSERT INTO discussion_poll_votes(post_id,user_id,position)
   VALUES ($1,$2,$3) ON CONFLICT (post_id,user_id) DO NOTHING`, postID, uid, position); err != nil {
			return status.Error(codes.Internal, "could not save vote")
		}
		if err := loadPolls(ctx, tx, account, []*discussions.Post{post}); err != nil {
			return err
		}
		for _, opt := range post.Poll {
			if opt.Selected && opt.Position == position {
				return nil
			}
		}
		return status.Error(codes.FailedPrecondition, "You already voted in this poll.")
	})
	return post, err
}
