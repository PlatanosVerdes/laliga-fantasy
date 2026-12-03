package state

import (
	"testing"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
)

// Félix Correia went from one rival to another and the page never heard: the market and the
// player count were all the rebuild compared.
func TestASaleBetweenRivalsMovesTheVersion(t *testing.T) {
	owner, cashA, cashB := "A", 40e6, 10e6
	world := New(tempProfile(t), func() (*model.Universe, error) {
		team := owner
		return &model.Universe{
			Players: []model.Player{{ID: "9", Name: "Félix Correia", OwnerTeamID: &team}},
			LeagueTeams: map[string]*model.LeagueTeam{
				"A": {TeamID: "A", EstimatedCash: cashA},
				"B": {TeamID: "B", EstimatedCash: cashB},
			},
		}, nil
	})
	if err := world.Refresh("start"); err != nil {
		t.Fatal(err)
	}
	_, before := world.RenderStamp()

	owner, cashA, cashB = "B", 76.7e6, 10e6-36.7e6
	if err := world.Refresh("traspaso"); err != nil {
		t.Fatal(err)
	}
	if _, after := world.RenderStamp(); after == before {
		t.Errorf("version stayed at %d after the player changed hands", after)
	}

	if err := world.Refresh("traspaso"); err != nil {
		t.Fatal(err)
	}
	_, again := world.RenderStamp()
	if err := world.Refresh("mercado"); err != nil {
		t.Fatal(err)
	}
	if _, last := world.RenderStamp(); last != again {
		t.Errorf("an identical world moved the version %d → %d", again, last)
	}
}
