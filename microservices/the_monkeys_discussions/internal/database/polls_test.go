package database

import (
	"slices"
	"testing"
)

func TestValidBallot(t *testing.T) {
	for _, bad := range [][]int32{nil, {}, {0}, {-1}, {7}, {1, 2, 1}, {1, 2, 3, 4, 5, 6, 6}} {
		if validBallot(bad, true) {
			t.Errorf("accepted %v", bad)
		}
	}
	if !validBallot([]int32{2}, false) || validBallot([]int32{1, 2}, false) {
		t.Fatal("single choice validation")
	}
	choices := []int32{4, 1, 2}
	if !validBallot(choices, true) || !slices.Equal(choices, []int32{1, 2, 4}) || !validBallot([]int32{6}, true) {
		t.Fatal("multiple choice normalization")
	}
}
