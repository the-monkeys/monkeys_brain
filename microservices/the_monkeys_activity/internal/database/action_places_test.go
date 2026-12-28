package database

import (
	"context"
	"strings"
	"testing"
)

func TestStaffPlacesOnlyAcceptsCoarsePublicNetworks(t *testing.T) {
	t.Setenv("ACTIVITY_GEOIP_PIPELINE", "test")
	var db ActivityDB
	for _, value := range []string{"81.2.69.142", "127.0.0.1", "10.0.0.0", "malformed", strings.Repeat("81.2.69.0,", 100) + "81.2.69.0"} {
		if _, err := db.ActionPlaces(context.Background(), value); err == nil {
			t.Fatal(value)
		}
	}
}
