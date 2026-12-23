package orbiter

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"time"

	"go.uber.org/zap"
)

// Run one bounded page per stream, committing records and cursors together.
// A transaction lock serializes replicas, including at initial startup.
func (c *client) sync(ctx context.Context, db *sql.DB, tenant string) (bool, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	var leader bool
	if e = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended('monkeys-orbiter:' || $1,0))", tenant).Scan(&leader); e != nil || !leader {
		return false, e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO orbiter_sync (tenant) VALUES ($1) ON CONFLICT DO NOTHING", tenant); e != nil {
		return false, e
	}
	var changes, visibility, scan string
	var generation int64
	var reconcile bool
	if e = tx.QueryRowContext(ctx, `SELECT changes_cursor,visibility_cursor,scan_cursor,scan_number,
 reconciled_at IS NULL OR reconciled_at<now()-interval '30 minutes' FROM orbiter_sync WHERE tenant=$1`, tenant).Scan(&changes, &visibility, &scan, &generation, &reconcile); e != nil {
		return false, e
	}
	repo := inbox{tx, tenant, generation}
	if reconcile {
		if scan == "" {
			repo.generation++
		}
		b, e := c.page(ctx, "articles", scan)
		if e != nil {
			return false, e
		}
		for _, a := range b.Items {
			if e = repo.save(ctx, a); e != nil {
				return false, e
			}
		}
		scan = b.Next
		if scan == "" {
			if _, e = tx.ExecContext(ctx, "UPDATE orbiter_source SET available=false,blog_id=NULL WHERE tenant=$1 AND scan_number<$2 AND available", tenant, repo.generation); e != nil {
				return false, e
			}
		}
	}
	more := scan != ""
	for _, route := range []string{"article-visibility", "changes"} {
		cursor := &changes
		if route == "article-visibility" {
			cursor = &visibility
		}
		b, e := c.page(ctx, route, *cursor)
		if e != nil {
			return false, e
		}
		if len(b.Items) > 0 {
			more = true
		}
		if e = c.apply(ctx, repo, b.Items); e != nil {
			return false, e
		}
		*cursor = b.Next
	}
	_, e = tx.ExecContext(ctx, `UPDATE orbiter_sync SET changes_cursor=$2,visibility_cursor=$3,scan_cursor=$4,scan_number=$5,
 reconciled_at=CASE WHEN $6 THEN now() ELSE reconciled_at END, checked_at=now() WHERE tenant=$1`, tenant, changes, visibility, scan, repo.generation, reconcile && scan == "")
	if e != nil {
		return false, e
	}
	return more, tx.Commit()
}

type inbox struct {
	*sql.Tx
	tenant     string
	generation int64
}

func (s inbox) hide(ctx context.Context, id string, revision int) error {
	_, e := s.ExecContext(ctx, "UPDATE orbiter_source SET available=false,blog_id=NULL WHERE tenant=$1 AND article_id=$2 AND revision<=$3", s.tenant, id, revision)
	return e
}
func (s inbox) save(ctx context.Context, a item) error {
	if !a.usable() {
		return s.hide(ctx, a.ID, a.Revision)
	}
	_, e := s.ExecContext(ctx, `INSERT INTO orbiter_source AS old
 (tenant,article_id,revision,title,source_url,source_published_at,summary_only,scan_number)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(tenant,article_id) DO UPDATE SET
 revision=excluded.revision,title=excluded.title,source_url=excluded.source_url,source_published_at=excluded.source_published_at,
 available=true,summary_only=excluded.summary_only,scan_number=excluded.scan_number,
 received_at=CASE WHEN old.revision=excluded.revision AND old.available THEN old.received_at ELSE now() END,
 blog_id=CASE WHEN old.revision=excluded.revision AND old.available AND NOT excluded.summary_only AND old.source_url=excluded.source_url THEN old.blog_id END
 WHERE old.revision<=excluded.revision`, s.tenant, a.ID, a.Revision, a.Title, a.URL, a.Published, a.Metadata.Kind != "article", s.generation)
	return e
}
func (c *client) apply(ctx context.Context, s inbox, items []item) error {
	reads := map[string]int{}
	for _, e := range items {
		switch e.Type {
		case "article.invalidated", "article.withdrawn":
			if err := s.hide(ctx, e.ArticleID, e.Revision); err != nil {
				return err
			}
			if reads[e.ArticleID] <= e.Revision {
				delete(reads, e.ArticleID)
			}
		case "article.created", "article.updated", "article.restored":
			reads[e.ArticleID] = max(reads[e.ArticleID], e.Revision)
		default:
			return errInvalid
		}
	}
	var last time.Time
	for id, rev := range reads {
		var known bool
		err := s.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM orbiter_source WHERE tenant=$1 AND article_id=$2 AND revision>=$3 AND available)", s.tenant, id, rev).Scan(&known)
		if err != nil {
			return err
		}
		if known {
			continue
		}
		if delay := 550*time.Millisecond - time.Since(last); delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		last = time.Now()
		var a item
		err = c.get(ctx, "articles/"+url.PathEscape(id)+"?visible_only=true", &a)
		if errors.Is(err, errMissing) {
			if err = s.hide(ctx, id, rev); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if a.ID != id || a.Revision < rev {
			return errInvalid
		}
		if err = s.save(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

func Start(ctx context.Context, db *sql.DB, log *zap.SugaredLogger) {
	tenant := os.Getenv("ORBITER_TENANT_ID")
	if tenant == "" {
		return
	}
	c, err := newClient(os.Getenv("ORBITER_URL"), os.Getenv("ORBITER_API_KEY"))
	if err != nil {
		log.Warn("Orbiter sync disabled: invalid configuration")
		return
	}
	go func() {
		delay := time.Duration(0)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			cycle, cancel := context.WithTimeout(ctx, 2*time.Minute)
			more, err := c.sync(cycle, db, tenant)
			cancel()
			switch {
			case err != nil:
				delay = min(time.Minute, max(5*time.Second, delay*2))
				if ctx.Err() == nil {
					log.Warnw("Orbiter unavailable, retaining last checkpoint", "retry", delay)
				}
			case more:
				delay = 600 * time.Millisecond
			default:
				delay = 5 * time.Second
			}
		}
	}()
}
