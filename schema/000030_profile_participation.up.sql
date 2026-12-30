CREATE INDEX IF NOT EXISTS idx_discussion_posts_public_author
    ON discussion_posts (author_id, created_at DESC, id DESC)
    WHERE status = 'visible' AND audience = 'public';

CREATE INDEX IF NOT EXISTS idx_discussion_replies_visible_author
    ON discussion_replies (author_id, created_at DESC, id DESC)
    WHERE status = 'visible';
