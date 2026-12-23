package publiccatalog

import (
	"net/url"
	"testing"
)

func TestCatalogQueryRejectsAmbiguousAndUnboundedSelectors(t *testing.T) {
	for _, raw := range []string{"", "orbiter=1&blog_id=foo", "orbiter=1&include_restricted=1", "orbiter=0", "limit=500", "partition=-1", "partition=01", "partition=18446744073709551616", "partitions=1&partition=0", "partitions=1&blog_id=a", "blog_id=a&include_restricted=1", "partition=0&offset=1", "partition=0&partition=1", "partitions=1&after_partition=", "blog_id=../private", "partition=0&include_restricted=0"} {
		values, _ := url.ParseQuery(raw)
		if _, err := ParseQuery(values); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestOrbiterCatalog(t *testing.T) {
	if _, err := ParseQuery(url.Values{"orbiter": {"1"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogRangeAndExclusiveManifestCursor(t *testing.T) {
	for _, tc := range []struct {
		query        string
		lower, upper int64
	}{{"partition=0", 0, 500}, {"partition=2", 1000, 1500}} {
		values, _ := url.ParseQuery(tc.query)
		request, err := ParseQuery(values)
		if err != nil {
			t.Fatal(err)
		}
		lower, upper, err := request.Bounds()
		if err != nil || lower != tc.lower || upper != tc.upper {
			t.Fatalf("bounds %d %d %v", lower, upper, err)
		}
	}
	values, _ := url.ParseQuery("partitions=1&after_partition=0")
	request, err := ParseQuery(values)
	if err != nil || !request.Partitions || request.AfterPartition != "0" {
		t.Fatalf("zero cursor lost: %+v %v", request, err)
	}
}

func TestCatalogLastInt64PartitionDoesNotOverflow(t *testing.T) {
	r := Request{Partition: "18446744073709551"}
	lower, upper, err := r.Bounds()
	if err != nil || lower != 9223372036854775500 || upper != 9223372036854775807 {
		t.Fatal(lower, upper, err)
	}
	if (Request{Partition: "18446744073709552"}).Validate() == nil {
		t.Fatal("overflowing partition accepted")
	}
}

func TestCatalogSourceRestrictionsCannotBecomeDefaultPublicValues(t *testing.T) {
	for _, row := range []map[string]any{{"is_draft": true}, {"is_archived": true}, {"is_scheduled": true}, {"is_private": true}, {"is_public": false}, {"is_deleted": true}, {"content_unavailable": true}, {"is_draft": "false"}, {"audience": "group_only"}, {"group_visibility": "unlisted"}, {"published_time": "2099-01-01T00:00:00Z"}, {"published_time": "invalid"}, {"status": "Draft"}} {
		if EligibleSource(row) {
			t.Fatal("restricted source accepted", row)
		}
	}
	if !EligibleSource(map[string]any{}) || !EligibleSource(map[string]any{"is_nsfw": true}) {
		t.Fatal("legacy defaults or separately admitted restricted locations lost")
	}
}
