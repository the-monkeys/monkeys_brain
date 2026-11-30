package database

import (
	"context"
	"database/sql"
	"time"

	modpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/common/moderation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const publicCatalogSize = 1000
const publicCatalogScanLimit = 10000

// Identical scope to the anonymous site feed; never joins a viewer or membership.
const publicCatalogSelect = `SELECT p.public_id, p.id, p.created_at FROM discussion_posts p LEFT JOIN groups g ON g.id = p.group_id WHERE p.status = 'visible' AND (
 (p.group_id IS NULL AND p.audience <> 'group_only')
 OR (g.visibility = 'public' AND g.status = 'published' AND p.audience = 'public')
)`

type catalogCandidate struct {
	publicID string
	id       int64
	created  time.Time
}
type publicCatalogCheck = func(context.Context, *modpb.CheckRequest) (*modpb.CheckResponse, error)

func validCatalogID(id string) bool {
	if len(id) == 0 || len(id) > 255 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ListPublicDiscussionIDs is a read-only projection. Reuse the policy store used
// by the gateway's moderation RPC, including attached-media scanner flags.
func (db *discussionDB) ListPublicDiscussionIDs(ctx context.Context, before string) ([]string, string, error) {
	return db.publicDiscussionIDs(ctx, before, moderation.NewStore(db.db).Check)
}

func catalogUnavailable() error {
	return status.Error(codes.Unavailable, "Public discussion discovery is temporarily unavailable.")
}

func checkedCatalogCandidates(ctx context.Context, candidates []catalogCandidate, check publicCatalogCheck) ([]bool, error) {
	allowed := make([]bool, len(candidates))
	for start := 0; start < len(candidates); start += 100 {
		end := start + 100
		if end > len(candidates) {
			end = len(candidates)
		}
		targets := make([]*modpb.Target, 0, end-start)
		for _, row := range candidates[start:end] {
			targets = append(targets, &modpb.Target{Kind: "discussion", Id: row.publicID})
		}
		res, err := check(ctx, &modpb.CheckRequest{Targets: targets})
		if err != nil || res == nil || len(res.Items) != len(targets) {
			return nil, catalogUnavailable()
		}
		for i, a := range res.Items {
			if a == nil || a.Target == nil || a.Target.Kind != "discussion" || a.Target.Id != targets[i].Id {
				return nil, catalogUnavailable()
			}
			if a.Reason == "not_found" {
				continue
			}
			if a.Revision < 1 || a.ScanStatus == "" {
				return nil, catalogUnavailable()
			}
			allowed[start+i] = !a.IsNsfw && a.Reason == "" && !a.Revealed && !a.CanReveal
		}
	}
	return allowed, nil
}

func (db *discussionDB) publicDiscussionIDs(ctx context.Context, before string, check publicCatalogCheck) ([]string, string, error) {
	if before != "" && !validCatalogID(before) {
		return nil, "", status.Error(codes.InvalidArgument, "Invalid public discussion cursor.")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cursor *catalogCandidate
	if before != "" {
		row := catalogCandidate{}
		err := db.db.QueryRowContext(ctx, publicCatalogSelect+` AND p.public_id = $1`, before).Scan(&row.publicID, &row.id, &row.created)
		if err == sql.ErrNoRows {
			return nil, "", status.Error(codes.InvalidArgument, "Invalid public discussion cursor.")
		}
		if err != nil {
			return nil, "", catalogUnavailable()
		}
		allowed, err := checkedCatalogCandidates(ctx, []catalogCandidate{row}, check)
		if err != nil {
			return nil, "", err
		}
		if !allowed[0] {
			return nil, "", status.Error(codes.InvalidArgument, "Invalid public discussion cursor.")
		}
		cursor = &row
	}
	ids := make([]string, 0, publicCatalogSize)
	for scanned := 0; scanned < publicCatalogScanLimit; {
		query := publicCatalogSelect
		args := []any{}
		if cursor != nil {
			query += ` AND (p.created_at, p.id) < ($1, $2)`
			args = append(args, cursor.created, cursor.id)
		}
		rows, err := db.db.QueryContext(ctx, query+` ORDER BY p.created_at DESC, p.id DESC LIMIT 1000`, args...)
		if err != nil {
			return nil, "", catalogUnavailable()
		}
		batch := make([]catalogCandidate, 0, publicCatalogSize)
		for rows.Next() {
			row := catalogCandidate{}
			if err = rows.Scan(&row.publicID, &row.id, &row.created); err != nil {
				break
			}
			if !validCatalogID(row.publicID) {
				err = catalogUnavailable()
				break
			}
			batch = append(batch, row)
		}
		rowsErr := rows.Err()
		rows.Close()
		if err != nil || rowsErr != nil {
			return nil, "", catalogUnavailable()
		}
		allowed, err := checkedCatalogCandidates(ctx, batch, check)
		if err != nil {
			return nil, "", err
		}
		for i, row := range batch {
			if !allowed[i] {
				continue
			}
			// Look ahead through moderation: no restricted ID is ever a continuation token.
			if len(ids) == publicCatalogSize {
				return ids, ids[len(ids)-1], nil
			}
			ids = append(ids, row.publicID)
		}
		if len(batch) < publicCatalogSize {
			return ids, "", nil
		}
		scanned += len(batch)
		cursor = &batch[len(batch)-1]
	}
	// Bound work even for long runs of masked records. Never claim a partial scan
	// is complete or expose its last (possibly restricted) candidate as a cursor.
	return nil, "", catalogUnavailable()
}
