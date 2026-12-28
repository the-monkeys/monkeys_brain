CREATE TABLE discussion_poll_options (
    post_id BIGINT NOT NULL REFERENCES discussion_posts(id) ON DELETE CASCADE,
    position SMALLINT NOT NULL CHECK (position BETWEEN 1 AND 6),
    label VARCHAR(100) NOT NULL CHECK (btrim(label) <> ''),
    PRIMARY KEY (post_id, position)
);

CREATE TABLE discussion_poll_votes (
    post_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    position SMALLINT NOT NULL,
    PRIMARY KEY (post_id, user_id),
    FOREIGN KEY (post_id, position)
        REFERENCES discussion_poll_options(post_id, position) ON DELETE CASCADE
);
CREATE INDEX discussion_poll_votes_user ON discussion_poll_votes (user_id);
