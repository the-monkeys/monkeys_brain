package database

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_event/pb"
)

func TestProfileEventsFilterBeforeCountsAndPagination(t *testing.T) {
	for _, viewer := range []string{"", "other", "host"} {
		t.Run("viewer="+viewer, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if viewer != "" {
				owner := 0
				if viewer == "host" {
					owner = 1
				}
				mock.ExpectQuery("SELECT COUNT").WithArgs(viewer, "organizer").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(owner))
			}
			scope := "u.username = \\$1 AND e.visibility = 'public'.*g.visibility = 'public' AND g.status = 'published'"
			if viewer == "host" {
				scope = "u.username = \\$1 AND e.status"
			}
			mock.ExpectQuery("SELECT .*" + scope).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			mock.ExpectQuery("SELECT .*" + scope + ".*LIMIT").WillReturnRows(sqlmock.NewRows([]string{"id"}))
			_, _, err = (&eventDB{db: db}).GetUserEvents(context.Background(), &pb.ListEventsReq{Username: "organizer", AccountId: viewer, Status: StatusPublished})
			if err != nil {
				t.Fatal(err)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProfileExcludesPrivateStatesAndRecurringDates(t *testing.T) {
	for _, state := range []string{"cancelled", "draft", "unknown"} {
		_, _, err := (&eventDB{}).GetUserEvents(context.Background(), &pb.ListEventsReq{Username: "host", Status: state})
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("accepted %s", state)
		}
	}
	f := &filter{}
	publicEventVisibility(f)
	if !f.publicOnly || !strings.Contains(upcomingDatesQuery, publicEventScope) {
		t.Fatal("recurrence dates must use the same public scope")
	}
}
