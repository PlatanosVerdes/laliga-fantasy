package config

import (
	"slices"
	"testing"
)

func TestALogLineReachesEverythingItFeeds(t *testing.T) {
	got := Closure("activity")
	for _, want := range []string{"activity", "squad", "standing", "money", "offers", "market"} {
		if !slices.Contains(got, want) {
			t.Errorf("activity does not reach %s: %v", want, got)
		}
	}
	if len(got) != 6 {
		t.Errorf("repeats or extras: %v", got)
	}
	if got := Closure("favourites"); !slices.Equal(got, []string{"favourites"}) {
		t.Errorf("a tag nothing depends on grew: %v", got)
	}
}

func TestEveryDependentIsADeclaredTag(t *testing.T) {
	for tag, dependents := range Dependents {
		for _, name := range append([]string{tag}, dependents...) {
			if _, ok := Tags[name]; !ok {
				t.Errorf("%s is not a cache tag", name)
			}
		}
	}
}
