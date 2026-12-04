-- Additive, opt-in meanings for existing topics. Do not rewrite/seed topics,
-- descriptions, categories, user_interest, or author-created General topics.
CREATE TABLE topic_senses (
 id UUID PRIMARY KEY,
 topic_id INTEGER NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
 sense_slug VARCHAR(80) NOT NULL CHECK (sense_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
 display_label VARCHAR(160) NOT NULL CHECK (char_length(btrim(display_label)) BETWEEN 1 AND 160),
 category VARCHAR(100) NOT NULL CHECK (char_length(btrim(category)) BETWEEN 1 AND 100),
 definition TEXT NOT NULL CHECK (char_length(btrim(definition)) BETWEEN 1 AND 4000),
 taxonomy_version VARCHAR(64) NOT NULL CHECK (taxonomy_version ~ '^[A-Za-z0-9][A-Za-z0-9._-]*$'),
 active BOOLEAN NOT NULL DEFAULT TRUE,
 definition_version BIGINT NOT NULL DEFAULT 1 CHECK (definition_version > 0),
 UNIQUE (topic_id, sense_slug)
);
-- Child senses follow legacy topic deletion; no operation on this table can
-- cascade in the opposite direction into topics or user_interest.
CREATE INDEX topic_senses_active_topics ON topic_senses(topic_id,sense_slug) WHERE active;
