package policies

import (
	"strings"
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

func TestAutoShieldPlan(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	round := schedule.Round{Week: 16, Start: start, End: start.Add(7 * 24 * time.Hour)}
	open := ShieldRoom{Window: schedule.Window{Open: true}, Known: true, Round: round,
		Richest: 40_000_000}
	booked := start.Add(48 * time.Hour).Format(time.RFC3339)

	mine := func(id string, clause float64, extra Row) Row {
		row := Row{"id": id, "name": "player " + id, "is_mine": true, "clause": clause,
			"player_team_id": "slot-" + id}
		for key, value := range extra {
			row[key] = value
		}
		return row
	}
	on := map[string]Policy{"1": {AutoShield: true}, "2": {AutoShield: true}}

	cases := []struct {
		name    string
		players []Row
		armed   map[string]Policy
		room    ShieldRoom
		want    map[string]string
		why     string
	}{
		{name: "window closed waits for it",
			players: []Row{mine("1", 10_000_000, nil)}, armed: on,
			room: ShieldRoom{Window: schedule.Window{OpensAt: "2026-12-19T16:15:00+01:00"},
				Known: true, Round: round, Richest: 40_000_000},
			want: map[string]string{"1": "esperando"}, why: "ventana"},
		{name: "clause locked waits for the unlock",
			players: []Row{mine("1", 10_000_000, Row{"clause_locked": true,
				"clause_locked_until": "2026-12-20T10:00:00+01:00"})}, armed: on, room: open,
			want: map[string]string{"1": "esperando"}, why: "bloqueada"},
		{name: "already shielded",
			players: []Row{mine("1", 10_000_000, Row{"shielded": true,
				"shielded_until": "2026-12-16T10:00:00+01:00"})}, armed: on, room: open,
			want: map[string]string{"1": "ninguna"}, why: "ya blindado hasta"},
		{name: "round spent by the log",
			players: []Row{mine("1", 10_000_000, nil)}, armed: on,
			room: ShieldRoom{Window: open.Window, Known: true, Round: round, Used: 2,
				Richest: open.Richest},
			want: map[string]string{"1": "sin_cupo"}, why: "jornada 16"},
		{name: "a shield booked by hand in the round keeps its place in the quota",
			players: []Row{mine("1", 10_000_000, nil), mine("3", 5_000_000, nil)},
			armed: map[string]Policy{"1": {AutoShield: true},
				"3": {Name: "player 3", Shield: true, ShieldAt: &booked}},
			room: ShieldRoom{Window: open.Window, Known: true, Round: round, Used: 1,
				Richest: open.Richest},
			want: map[string]string{"1": "sin_cupo"}},
		{name: "a manual booking on him leaves him to it",
			players: []Row{mine("1", 10_000_000, nil)},
			armed:   map[string]Policy{"1": {AutoShield: true, Shield: true, ShieldAt: &booked}},
			room:    open, want: map[string]string{"1": "ninguna"}, why: "programado"},
		{name: "nobody can pay his clause",
			players: []Row{mine("1", 50_000_000, nil)}, armed: on, room: open,
			want: map[string]string{"1": "ninguna"}, why: "nadie puede pagar"},
		{name: "no calendar, no quota to judge",
			players: []Row{mine("1", 10_000_000, nil)}, armed: on,
			room: ShieldRoom{Window: open.Window, Richest: open.Richest},
			want: map[string]string{"1": "esperando"}, why: "calendario"},
		{name: "two candidates: only the lowest clause acts",
			players: []Row{mine("1", 20_000_000, nil), mine("2", 8_000_000, nil)},
			armed:   on, room: open,
			want: map[string]string{"1": "esperando", "2": "blindar"}},
		{name: "not mine is not planned",
			players: []Row{{"id": "1", "name": "gone", "is_mine": false, "clause": 1.0}},
			armed:   on, room: open, want: map[string]string{}},
		{name: "switch off is not planned",
			players: []Row{mine("1", 10_000_000, nil)},
			armed:   map[string]Policy{"1": {AlwaysList: true}}, room: open,
			want: map[string]string{}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			plan := AutoShieldPlan(test.players, test.armed, test.room)
			got := map[string]string{}
			for _, row := range plan {
				got[text(row["player_id"])] = text(row["action"])
				if test.why != "" && !strings.Contains(text(row["why"]), test.why) {
					t.Errorf("why %q does not say %q", text(row["why"]), test.why)
				}
			}
			if len(got) != len(test.want) {
				t.Fatalf("plan %v, want %v", got, test.want)
			}
			for id, action := range test.want {
				if got[id] != action {
					t.Errorf("player %s: %q, want %q (%v)", id, got[id], action, plan)
				}
			}
			for _, row := range plan {
				if text(row["action"]) == "blindar" &&
					(Doable["blindar"] != "shield_player" || row["player_team_id"] == nil) {
					t.Errorf("a shield goes by squad slot: %v", row)
				}
			}
		})
	}
}

func TestAutoShieldKeepsTheEntryAlive(t *testing.T) {
	t.Parallel()
	if (Policy{ID: "1", AutoShield: true}).silent() {
		t.Error("an entry with only autoblindaje still asks for something")
	}
	armed := map[string]Policy{"1": {ID: "1", AutoShield: true, Shield: true}}
	if _, err := clearOne(armed, "1", "shield"); err != nil {
		t.Fatal(err)
	}
	if !armed["1"].AutoShield {
		t.Error("clearing the booked shield took the switch with it")
	}
	if _, err := clearOne(armed, "1", "auto_shield"); err != nil {
		t.Fatal(err)
	}
	if _, kept := armed["1"]; kept {
		t.Error("with the switch off and nothing else the entry goes")
	}
}
