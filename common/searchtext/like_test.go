package searchtext

import "testing"

func TestLiteral(t *testing.T) {
	if Literal("  30%_off!  ") != "30!%!_off!!" {
		t.Fatal("wildcards were not escaped")
	}
}
