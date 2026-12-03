package advice

import "testing"

// papi overtakes me: he goes up two, I go down one, and the arrows stay until the order changes.
func TestRankMovesKeepTheLastChangeUntilTheNext(t *testing.T) {
	moves := &rankMoves{}
	if got := moves.observe(15, map[string]int{"me": 1, "rata": 2, "papi": 3}); len(got) != 0 {
		t.Errorf("the first order has nothing to compare with: %v", got)
	}
	got := moves.observe(15, map[string]int{"papi": 1, "me": 2, "rata": 3})
	if got["papi"] != 2 || got["me"] != -1 || got["rata"] != -1 {
		t.Errorf("moves %v", got)
	}
	if again := moves.observe(15, map[string]int{"papi": 1, "me": 2, "rata": 3}); again["papi"] != 2 {
		t.Errorf("the arrows went with the next refresh: %v", again)
	}
	if next := moves.observe(16, map[string]int{"papi": 1, "me": 2, "rata": 3}); len(next) != 0 {
		t.Errorf("a new matchday starts without arrows: %v", next)
	}
}
