CREATE TABLE orbiter_sync (
    tenant TEXT PRIMARY KEY,
    changes_cursor TEXT NOT NULL DEFAULT '',
    visibility_cursor TEXT NOT NULL DEFAULT '',
    scan_cursor TEXT NOT NULL DEFAULT '',
    scan_number BIGINT NOT NULL DEFAULT 0,
    reconciled_at TIMESTAMPTZ,
    checked_at TIMESTAMPTZ
);

-- Source records are private research references. They are never blog bodies.
CREATE TABLE orbiter_source (
    tenant TEXT NOT NULL REFERENCES orbiter_sync(tenant),
    article_id UUID NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    title TEXT NOT NULL,
    source_url TEXT NOT NULL,
    source_published_at TIMESTAMPTZ,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    scan_number BIGINT NOT NULL,
    summary_only BOOLEAN NOT NULL,
    available BOOLEAN NOT NULL DEFAULT true,
    blog_id VARCHAR(255) REFERENCES blog(blog_id) ON DELETE SET NULL,
    PRIMARY KEY (tenant, article_id),
    UNIQUE (tenant, blog_id)
);
CREATE INDEX orbiter_inbox ON orbiter_source (tenant, received_at DESC, article_id);
