package discussions

import (
	"strings"
	"testing"
)

func TestPollOptions(t *testing.T) {
	for _, tc := range []struct {
		body   string
		labels []string
	}{
		{" ", []string{"yes", "no"}}, {"Question", nil}, {"Question", []string{"yes"}},
		{"Question", []string{"yes", "\t "}}, {"Question", []string{"One two", " one  TWO "}},
		{"Question", []string{"one", strings.Repeat("界", 101)}},
		{"Question", []string{"one", "two", "three", "four", "five", "six", "seven"}},
	} {
		if _, err := ValidatePoll(tc.body, tc.labels); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	got, err := ValidatePoll("Question", []string{"  One  two ", strings.Repeat("界", 100)})
	if err != nil || len(got) != 2 || got[0] != "One two" {
		t.Fatalf("got %v %v", got, err)
	}
}
