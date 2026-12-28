-- Keep one immutable ballot per voter. Its first (lowest) choice stays
-- compatible with single-choice polls and their existing unique key.
ALTER TABLE discussion_posts ADD COLUMN poll_multiple boolean NOT NULL DEFAULT false;

CREATE TABLE discussion_poll_extra_choices (
    post_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    position SMALLINT NOT NULL,
    PRIMARY KEY (post_id, user_id, position),
    FOREIGN KEY (post_id, user_id)
        REFERENCES discussion_poll_votes(post_id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (post_id, position)
        REFERENCES discussion_poll_options(post_id, position) ON DELETE CASCADE
);
