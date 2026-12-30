-- pg_trgm is installed by 000007. Do not index private posts or removed text.
CREATE INDEX IF NOT EXISTS idx_discussion_public_body_trgm
    ON discussion_posts USING gin (body gin_trgm_ops)
    WHERE status = 'visible' AND audience = 'public';

CREATE INDEX IF NOT EXISTS idx_discussion_visible_reply_body_trgm
    ON discussion_replies USING gin (body gin_trgm_ops)
    WHERE status = 'visible';
