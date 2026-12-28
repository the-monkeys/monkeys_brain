-- Unreleased poll builds also used 27. Preserve their options and votes.
CREATE TABLE IF NOT EXISTS discussion_poll_options (
    post_id BIGINT NOT NULL REFERENCES discussion_posts(id) ON DELETE CASCADE,
    position SMALLINT NOT NULL CHECK (position BETWEEN 1 AND 6),
    label VARCHAR(100) NOT NULL CHECK (btrim(label) <> ''),
    PRIMARY KEY (post_id, position)
);

CREATE TABLE IF NOT EXISTS discussion_poll_votes (
    post_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    position SMALLINT NOT NULL,
    PRIMARY KEY (post_id, user_id),
    FOREIGN KEY (post_id, position)
        REFERENCES discussion_poll_options(post_id, position) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS discussion_poll_votes_user ON discussion_poll_votes (user_id);

-- An existing table with incompatible columns or missing conflict keys must
-- fail migration, rather than silently ship a reader that cannot accept votes.
EXPLAIN INSERT INTO discussion_poll_options (post_id, position, label)
    VALUES (1, 1, 'check') ON CONFLICT (post_id, position) DO NOTHING;
EXPLAIN INSERT INTO discussion_poll_votes (post_id, user_id, position)
    VALUES (1, 1, 1) ON CONFLICT (post_id, user_id) DO NOTHING;
