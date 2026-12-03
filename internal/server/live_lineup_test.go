package server

import (
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/state"
)

func liveServer(t *testing.T, now time.Time, kickoffs map[string]time.Time) *Server {
	t.Helper()
	mine, points := "me", 34.0
	nine, six := 9.0, 6.0
	world := state.New(tempProfile(t), func() (*model.Universe, error) {
		universe := &model.Universe{Week: api.Week{WeekNumber: 15}, MyTeamID: &mine,
			LeagueTeams: map[string]*model.LeagueTeam{"me": {TeamID: "me", LivePoints: &points}},
			Lineups: map[string][]model.LineupPlayer{"me": {
				{ID: "1", Name: "Vinícius", TeamID: "C1", PositionID: 4, Points: &nine},
				{ID: "2", Name: "Rodri", TeamID: "C2", PositionID: 3, Points: &six},
				{ID: "3", Name: "Almeida", TeamID: "C3", PositionID: 4},
			}}}
		for club, kickoff := range kickoffs {
			universe.Fixtures = append(universe.Fixtures, model.Fixture{ID: club, Week: 15,
				Kickoff: kickoff.Format(time.RFC3339), LocalID: club, VisitorID: club + "x"})
		}
		return universe, nil
	})
	if err := world.Refresh("arranque"); err != nil {
		t.Fatal(err)
	}
	return New(world, Options{LeagueID: "L", MyTeamID: "me", Profile: tempProfile(t)})
}

// Vinícius is on the pitch, Rodri has finished, Almeida has not played yet.
func TestThePitchKnowsWhoIsPlayingAndWhatEachHasScored(t *testing.T) {
	now := time.Now()
	server := liveServer(t, now, map[string]time.Time{"C1": now.Add(-30 * time.Minute),
		"C2": now.Add(-3 * time.Hour), "C3": now.Add(2 * time.Hour)})
	live := server.liveLineup(now)
	if live == nil {
		t.Fatal("no live data in the middle of the matchday")
	}
	if live["points"] != 34.0 || live["week"] != 15 {
		t.Errorf("total %v, week %v", live["points"], live["week"])
	}
	players := live["players"].(map[string]any)
	vini, rodri, almeida := players["1"].(map[string]any), players["2"].(map[string]any),
		players["3"].(map[string]any)
	if vini["playing"] != true || vini["points"] != 9.0 {
		t.Errorf("Vinícius %v", vini)
	}
	if rodri["playing"] != false || rodri["points"] != 6.0 {
		t.Errorf("Rodri %v", rodri)
	}
	if _, scored := almeida["points"]; scored || almeida["playing"] != false {
		t.Errorf("Almeida %v", almeida)
	}
}

func TestThePitchHasNoLiveDataBeforeTheFirstKickOff(t *testing.T) {
	now := time.Now()
	server := liveServer(t, now, map[string]time.Time{"C1": now.Add(time.Hour)})
	if live := server.liveLineup(now); live != nil {
		t.Errorf("live data before the matchday: %v", live)
	}
}
