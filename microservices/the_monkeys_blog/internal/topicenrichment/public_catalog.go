package topicenrichment

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/constants"
)

// The established primary readers disable TLS. Preserve that default only for
// inference-off configurations without an explicit semantic TLS setting.
func publicCatalogRegistryConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return nil
	}
	selected := *cfg
	if !selected.TopicSemantics.Enabled && selected.TopicSemantics.DBSSLMode == "" {
		selected.TopicSemantics.DBSSLMode = "disable"
	}
	return &selected
}
func OpenPublicCatalogRegistry(cfg *config.Config) (*SQLRegistry, error) {
	return OpenSQLRegistry(publicCatalogRegistryConfig(cfg))
}

// Reuse the existing lazy pool. SQL identities are internal candidates only;
// source restrictions and current anonymous moderation must still approve them.
const publicCatalogFrom = ` FROM blog b JOIN user_account u ON u.id=b.user_id LEFT JOIN groups g ON g.id=b.group_id WHERE b.status=$1 AND b.audience='public' AND COALESCE(g.visibility,'') NOT IN ('private','unlisted')`

func (r *SQLRegistry) PublicCatalogPartitions(ctx context.Context, after string) (publiccatalog.Manifest, error) {
	result := publiccatalog.Manifest{Version: publiccatalog.Version, Partitions: []string{}}
	last := int64(-1)
	if after != "" {
		var err error
		last, err = publiccatalog.PartitionNumber(after)
		if err != nil {
			return result, err
		}
	}
	if r == nil || r.db == nil {
		return result, ErrRuntimeUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT (b.id-1)/500 AS partition`+publicCatalogFrom+` AND (b.id-1)/500>$2 ORDER BY partition LIMIT 5001`, constants.BlogStatusPublished, last)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var number int64
		if err := rows.Scan(&number); err != nil {
			return result, err
		}
		value := strconv.FormatInt(number, 10)
		if _, err := publiccatalog.PartitionNumber(value); err != nil || number <= last {
			return result, fmt.Errorf("invalid catalog partition ordering")
		}
		if len(result.Partitions) == publiccatalog.ManifestSize {
			result.NextPartition = result.Partitions[len(result.Partitions)-1]
			break
		}
		result.Partitions = append(result.Partitions, value)
		last = number
	}
	return result, rows.Err()
}

func (r *SQLRegistry) PublicCatalogIDs(ctx context.Context, request publiccatalog.Request) ([]string, error) {
	ids := []string{}
	if request.Validate() != nil || request.Partitions {
		return nil, fmt.Errorf("invalid article catalog request")
	}
	if r == nil || r.db == nil {
		return nil, ErrRuntimeUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	query := `SELECT b.blog_id` + publicCatalogFrom
	args := []any{constants.BlogStatusPublished}
	if request.Orbiter {
		tenant, editor := os.Getenv("ORBITER_TENANT_ID"), os.Getenv("ORBITER_EDITOR_ACCOUNT_ID")
		if tenant == "" || editor == "" {
			return ids, nil
		}
		// A missed poll cannot withdraw an editor's already-public Monkeys story.
		query += ` AND u.account_id=$2 AND b.blog_id IN (
    SELECT s.blog_id FROM orbiter_source s JOIN orbiter_sync x USING(tenant)
    WHERE s.tenant=$3 AND s.available AND NOT s.summary_only AND s.blog_id IS NOT NULL
    AND x.checked_at IS NOT NULL AND x.reconciled_at IS NOT NULL)
    ORDER BY b.id DESC LIMIT 40`
		args = append(args, editor, tenant)
	} else if request.Partition != "" {
		lower, upper, _ := request.Bounds()
		query += ` AND b.id>$2 AND b.id<=$3 ORDER BY b.id LIMIT 500`
		args = append(args, lower, upper)
	} else {
		query += ` AND b.blog_id=$2 LIMIT 1`
		args = append(args, request.BlogID)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !publiccatalog.ValidID(id) || seen[id] || len(ids) >= publiccatalog.PageSize || request.BlogID != "" && id != request.BlogID {
			return nil, fmt.Errorf("invalid catalog identity")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
