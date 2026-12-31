package database

import (
	"context"
	"database/sql"
)

// DiscussionParticipants derives the recipient at delivery time. A reply whose
// parent disappeared must never fall back to notifying the thread owner.
func (db *notificationDB) DiscussionParticipants(ctx context.Context, accountID, discussionID, replyID string) (actor, recipient string, nested bool, err error) {
	err = db.db.QueryRowContext(ctx, `
        SELECT a.username, u.username, r.parent_reply_id IS NOT NULL
        FROM discussion_posts p
        JOIN user_account a ON a.account_id = $1
        JOIN user_status ast ON ast.id = a.user_status AND lower(ast.status) = 'active'
        LEFT JOIN discussion_replies r ON r.public_id = $3 AND r.post_id = p.id
            AND r.author_id = a.id AND r.status = 'visible'
        LEFT JOIN discussion_replies parent ON parent.id = r.parent_reply_id
            AND parent.post_id = p.id AND parent.status = 'visible'
        JOIN user_account u ON u.id = CASE WHEN r.parent_reply_id IS NULL
            THEN p.author_id ELSE parent.author_id END
        JOIN user_status ust ON ust.id = u.user_status AND lower(ust.status) = 'active'
        LEFT JOIN groups g ON g.id = p.group_id
        WHERE p.public_id = $2 AND p.status = 'visible' AND a.id <> u.id
          AND (r.id IS NOT NULL OR ($3 = '' AND EXISTS (
            SELECT 1 FROM discussion_likes l WHERE l.post_id = p.id AND l.user_id = a.id
          )))
          AND ((p.group_id IS NULL AND p.audience = 'public') OR
            (g.status = 'published' AND ((g.visibility = 'public' AND p.audience = 'public') OR
              EXISTS (SELECT 1 FROM group_members m WHERE m.group_id = g.id
                      AND m.user_id = u.id AND m.status = 'active'))))
    `, accountID, discussionID, replyID).Scan(&actor, &recipient, &nested)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}
