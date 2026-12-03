package state

import (
	"testing"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
)

// Félix Correia from Pavel to papi: one line for the move, and both rivals' cash, biggest first;
// our own cash is the effect notice's.
func TestLeagueNewsListsTheMoveAndBothBalances(t *testing.T) {
	player, buyer, seller := "Félix Correia", "-papi—", "PavelmacuFC"
	amount := 36.7e6
	fresh := []model.Event{{TypeID: 1, Kind: "traspaso", Player: &player, Buyer: &buyer,
		Seller: &seller, Amount: &amount}}
	papi, pavel, me := "-papi—", "PavelmacuFC", "PlatanosVerdes"
	mine := "T3"
	after := &model.Universe{MyTeamID: &mine, LeagueTeams: map[string]*model.LeagueTeam{
		"T1": {TeamID: "T1", Manager: &papi, EstimatedCash: 3.3e6},
		"T2": {TeamID: "T2", Manager: &pavel, EstimatedCash: 46.7e6},
		"T3": {TeamID: "T3", Manager: &me, EstimatedCash: 5e6},
		"T4": {TeamID: "T4", EstimatedCash: 1e6},
	}}
	before := map[string]teamCash{"T1": {"-papi—", 40e6}, "T2": {"PavelmacuFC", 10e6},
		"T3": {"PlatanosVerdes", 9e6}, "T4": {"T4", 1e6}}

	moves, more, cash := LeagueNews(fresh, before, after)
	if len(moves) != 1 || moves[0].Player != player || moves[0].Seller != seller || more != 0 {
		t.Fatalf("moves %+v, more %d", moves, more)
	}
	if len(cash) != 2 {
		t.Fatalf("cash %+v, want papi and Pavel only", cash)
	}
	for _, row := range cash {
		if row.Manager == me {
			t.Error("our own cash is in the league notice")
		}
	}
	if cash[0].Delta != -36.7e6 && cash[0].Delta != 36.7e6 {
		t.Errorf("first row %+v", cash[0])
	}
}

func TestLeagueNewsCountsWhatItDoesNotList(t *testing.T) {
	fresh := make([]model.Event, NewsLimit+3)
	moves, more, _ := LeagueNews(fresh, nil, nil)
	if len(moves) != NewsLimit || more != 3 {
		t.Errorf("listed %d, counted %d more", len(moves), more)
	}
}
