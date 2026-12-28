package database

import (
	"context"
	"database/sql"
	"slices"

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
	rows, err := q.QueryContext(ctx, `
WITH polls AS (
 SELECT p.id, p.public_id, mine.user_id AS viewer
 FROM discussion_posts p
 LEFT JOIN discussion_poll_votes mine ON mine.post_id=p.id
  AND mine.user_id=(SELECT id FROM user_account WHERE account_id=$1 AND account_id<>'')
 WHERE p.public_id=ANY($2) AND p.status='visible'
), choices AS (
 SELECT v.post_id,v.position,v.user_id,true AS first_choice
 FROM polls p JOIN discussion_poll_votes v ON v.post_id=p.id WHERE p.viewer IS NOT NULL
 UNION ALL
 SELECT e.post_id,e.position,e.user_id,false
 FROM polls p JOIN discussion_poll_extra_choices e ON e.post_id=p.id WHERE p.viewer IS NOT NULL
)
SELECT p.public_id,o.position,o.label,COUNT(c.user_id),
 COALESCE(bool_or(c.user_id=p.viewer),false),
 SUM(COUNT(*) FILTER (WHERE c.first_choice)) OVER (PARTITION BY p.id)::int
 FROM polls p JOIN discussion_poll_options o ON o.post_id=p.id
 LEFT JOIN choices c ON c.post_id=o.post_id AND c.position=o.position
 GROUP BY p.id,p.public_id,o.position,o.label ORDER BY p.public_id,o.position`, account, ids)
	if err != nil {
		return status.Error(codes.Internal, "could not load poll options")
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var opt discussions.PollOption
		var voters int32
		if err := rows.Scan(&id, &opt.Position, &opt.Label, &opt.Votes, &opt.Selected, &voters); err != nil || byID[id] == nil {
			return status.Error(codes.Internal, "invalid poll result")
		}
		byID[id].PollVoters = voters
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

func (db *discussionDB) VoteDiscussion(ctx context.Context, account, id string, positions []int32) (*discussions.Post, error) {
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
		if !validBallot(positions, post.PollMultiple) {
			return status.Error(codes.InvalidArgument, "Choose valid poll options.")
		}
		var postID int64
		err = tx.QueryRowContext(ctx, `SELECT p.id FROM discussion_posts p
    WHERE p.public_id=$1 AND p.status='visible' AND (
        SELECT count(*) FROM discussion_poll_options o WHERE o.post_id=p.id AND o.position=ANY($2::int[])
    )=$3 FOR SHARE OF p`, id, positions, len(positions)).Scan(&postID)
		if err == sql.ErrNoRows {
			return status.Error(codes.InvalidArgument, "Choose an available option.")
		}
		if err != nil {
			return status.Error(codes.Internal, "could not verify poll")
		}
		// The unique voter row arbitrates concurrent requests. Only its creator
		// can write the rest of this ballot, in the same transaction.
		res, err := tx.ExecContext(ctx, `INSERT INTO discussion_poll_votes(post_id,user_id,position)
   VALUES ($1,$2,$3) ON CONFLICT (post_id,user_id) DO NOTHING`, postID, uid, positions[0])
		if err != nil {
			return status.Error(codes.Internal, "could not save vote")
		}
		if n, _ := res.RowsAffected(); n == 1 && len(positions) > 1 {
			_, err = tx.ExecContext(ctx, `INSERT INTO discussion_poll_extra_choices (post_id,user_id,position)
				SELECT $1,$2,unnest($3::int[])`, postID, uid, positions[1:])
			if err != nil {
				return status.Error(codes.Internal, "could not save choices")
			}
		}
		if err := loadPolls(ctx, tx, account, []*discussions.Post{post}); err != nil {
			return err
		}
		var selected []int32
		for _, opt := range post.Poll {
			if opt.Selected {
				selected = append(selected, opt.Position)
			}
		}
		if !slices.Equal(positions, selected) {
			return status.Error(codes.FailedPrecondition, "You already voted in this poll.")
		}
		return nil
	})
	return post, err
}

// Order is irrelevant. Identical retries, including reordered selections, are safe.
func validBallot(positions []int32, multiple bool) bool {
	if len(positions) == 0 || len(positions) > 6 || (!multiple && len(positions) > 1) {
		return false
	}
	slices.Sort(positions)
	for i, p := range positions {
		if p < 1 || p > 6 || (i > 0 && positions[i-1] == p) {
			return false
		}
	}
	return true
}
