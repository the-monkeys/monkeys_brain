package blog

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/logger"
)

type orbiterDesk struct {
	db             *sql.DB
	tenant, editor string
}

func registerOrbiterDesk(r *gin.Engine, cfg *config.Config, auth, limit gin.HandlerFunc) {
	feed := &headlineFeed{endpoint: os.Getenv("ORBITER_HEADLINES_URL")}
	r.GET("/api/v2/orbiter/headlines", limit, feed.serve)
	r.GET("/api/v2/orbiter/stories/:id", limit, feed.story)
	d := orbiterDesk{tenant: os.Getenv("ORBITER_TENANT_ID"), editor: os.Getenv("ORBITER_EDITOR_ACCOUNT_ID")}
	if d.tenant == "" || d.editor == "" {
		return
	}
	db, err := config.OpenOrbiterDB(cfg)
	if err != nil {
		return
	}
	d.db = db
	inbox := r.Group("/api/v2/orbiter/inbox", limit, auth)
	inbox.GET("", d.handle)
	inbox.PUT("/:id", d.handle)
}
func (d orbiterDesk) handle(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if d.editor == "" || d.tenant == "" || c.GetString("accountId") != d.editor {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	unavailable := func(stage string, err error) {
		// Log the failure class only. Driver messages can contain private data.
		var pg *pq.Error
		reason := "database"
		if ctx.Err() != nil {
			reason = ctx.Err().Error()
		} else if errors.As(err, &pg) {
			reason = string(pg.Code)
		}
		logger.ZapSugar().Errorw("orbiter inbox unavailable", "stage", stage, "reason", reason)
		c.AbortWithStatus(http.StatusServiceUnavailable)
	}
	if c.Request.Method == http.MethodPut {
		var input struct {
			Revision int     `json:"revision"`
			BlogID   *string `json:"blog_id"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
		if c.ContentType() != "application/json" || uuid.Validate(c.Param("id")) != nil || c.ShouldBindJSON(&input) != nil || input.Revision < 1 || input.BlogID == nil || (*input.BlogID != "" && !publiccatalog.ValidID(*input.BlogID)) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		// A link is editorial selection only. Never publish, edit or unhide a blog.
		result, err := d.db.ExecContext(ctx, `UPDATE orbiter_source s SET blog_id=NULLIF($4,'')
    WHERE tenant=$1 AND article_id=$2 AND revision=$3 AND ($4='' OR (
    available AND NOT summary_only AND (s.blog_id IS NULL OR s.blog_id=$4)
    AND EXISTS (SELECT 1 FROM orbiter_sync WHERE tenant=$1 AND checked_at>now()-interval '5 minutes' AND reconciled_at IS NOT NULL)
    AND EXISTS (SELECT 1 FROM blog b JOIN user_account u ON u.id=b.user_id
    LEFT JOIN groups g ON b.group_id=g.id WHERE b.blog_id=$4 AND u.account_id=$5 AND b.status=$6
    AND b.audience='public' AND COALESCE(g.visibility,'') NOT IN ('private','unlisted'))))`, d.tenant, c.Param("id"), input.Revision, *input.BlogID, d.editor, constants.BlogStatusPublished)
		if err != nil {
			var conflict *pq.Error
			if !errors.As(err, &conflict) || conflict.Code != "23505" {
				unavailable("link", err)
				return
			}
			c.AbortWithStatus(http.StatusConflict)
			return
		}
		if n, _ := result.RowsAffected(); n != 1 {
			c.AbortWithStatus(http.StatusConflict)
			return
		}
		c.Status(http.StatusNoContent)
		return
	}
	page, err := strconv.Atoi(c.DefaultQuery("page", "0"))
	if err != nil || page < 0 || page > 10000 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	rows, err := d.db.QueryContext(ctx, `SELECT article_id,revision,title,source_url,summary_only,COALESCE(blog_id,''),source_published_at
 FROM orbiter_source JOIN orbiter_sync USING(tenant)
 WHERE tenant=$1 AND available AND checked_at>now()-interval '5 minutes' AND reconciled_at IS NOT NULL
 ORDER BY received_at DESC, article_id LIMIT 51 OFFSET $2`, d.tenant, page*50)
	if err != nil {
		unavailable("list", err)
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var id, title, source, blog string
		var rev int
		var summary bool
		var published *time.Time
		if err := rows.Scan(&id, &rev, &title, &source, &summary, &blog, &published); err != nil {
			unavailable("scan", err)
			return
		}
		items = append(items, gin.H{"id": id, "revision": rev, "title": title, "source_url": source, "blog_id": blog, "summary_only": summary, "published_at": published})
	}
	if err := rows.Err(); err != nil {
		unavailable("read", err)
		return
	}
	c.JSON(200, gin.H{"items": items[:min(50, len(items))], "has_more": len(items) > 50})
}
