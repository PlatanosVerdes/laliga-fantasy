package model

import (
	"testing"
	"time"
)

// Félix Correia from Pavel to papi touches those two squads and nobody else's.
func TestALogLineTouchesOnlyTheTeamsItNames(t *testing.T) {
	events := []map[string]any{
		{"id": "a", "activityTypeId": 1, "user1Id": "papi", "user2Id": "pavel",
			"createdAt": "2026-12-03T14:26:28+01:00"},
		{"raw": map[string]any{"id": "b", "activityTypeId": 33, "user1Id": "me",
			"createdAt": "2026-12-03T13:17:42+01:00"}},
		{"id": "c", "createdAt": "2026-12-03T09:00:00"},
	}
	teams := map[string]string{"papi": "T1", "pavel": "T2", "me": "T3", "quiet": "T4"}
	moves := ReadLogMoves(events, teams)

	at := func(clock string) time.Time {
		when, _ := time.Parse(time.RFC3339, clock)
		return when
	}
	if !moves.Latest.Equal(at("2026-12-03T14:26:28+01:00")) {
		t.Errorf("latest %v", moves.Latest)
	}
	for team, want := range map[string]time.Time{"T1": at("2026-12-03T14:26:28+01:00"),
		"T2": at("2026-12-03T14:26:28+01:00"), "T3": at("2026-12-03T13:17:42+01:00")} {
		if !moves.Teams[team].Equal(want) {
			t.Errorf("%s last touched %v, want %v", team, moves.Teams[team], want)
		}
	}
	if !moves.Teams["T4"].IsZero() || !moves.All.IsZero() {
		t.Errorf("an untouched team was marked: %v, all %v", moves.Teams["T4"], moves.All)
	}
}

// A manager missing from the standings could be anybody, so every squad goes.
func TestAnUnknownManagerTouchesEveryTeam(t *testing.T) {
	events := []map[string]any{{"user1Id": "newcomer", "createdAt": "2026-12-03T10:00:00+01:00"}}
	if moves := ReadLogMoves(events, map[string]string{}); moves.All.IsZero() {
		t.Error("a line from an unknown manager touched nobody")
	}
}
