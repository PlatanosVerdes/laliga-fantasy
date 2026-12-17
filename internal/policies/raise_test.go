package policies

import (
	"strings"
	"testing"
	"time"
)

func TestRaisePlan(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 19, 0, 0, 0, time.UTC)
	stamp := func(offset time.Duration) *string {
		value := now.Add(offset).Format(time.RFC3339)
		return &value
	}
	squad := func(extra ...Row) []Row {
		rows := []Row{
			{"id": "gk", "name": "Keeper", "is_mine": true, "position_id": 1.0, "xpts": 4.0},
			{"id": "d1", "name": "Def 1", "is_mine": true, "position_id": 2.0, "xpts": 4.0},
			{"id": "d2", "name": "Def 2", "is_mine": true, "position_id": 2.0, "xpts": 4.0},
			{"id": "d3", "name": "Def 3", "is_mine": true, "position_id": 2.0, "xpts": 4.0},
			{"id": "m1", "name": "Mid 1", "is_mine": true, "position_id": 3.0, "xpts": 4.0},
			{"id": "m2", "name": "Mid 2", "is_mine": true, "position_id": 3.0, "xpts": 4.0},
			{"id": "m3", "name": "Mid 3", "is_mine": true, "position_id": 3.0, "xpts": 4.0},
			{"id": "f1", "name": "Fwd 1", "is_mine": true, "position_id": 4.0, "xpts": 4.0},
			{"id": "bench", "name": "Bench", "is_mine": true, "position_id": 3.0, "xpts": 1.0},
		}
		return append(rows, extra...)
	}
	star := Row{"id": "star", "name": "Rodri", "is_mine": true, "position_id": 3.0,
		"xpts": 9.0, "clause": 20e6, "player_team_id": "s1"}
	sub := Row{"id": "sub", "name": "Suplente", "is_mine": true, "position_id": 4.0,
		"xpts": 6.0, "clause": 8e6, "player_team_id": "s2"}
	booked := func(at *string, pay float64) Policy {
		return Policy{RaiseAt: at, RaiseAmount: &pay}
	}

	cases := []struct {
		name    string
		players []Row
		armed   map[string]Policy
		cash    float64
		want    map[string]string
		reason  map[string]string
	}{
		{"not due yet waits for its hour", squad(star),
			map[string]Policy{"star": booked(stamp(time.Hour), 1e6)}, 10e6,
			map[string]string{"star": "esperando"}, map[string]string{"star": "la subo"}},
		{"due within grace is paid", squad(star),
			map[string]Policy{"star": booked(stamp(-time.Minute), 1e6)}, 10e6,
			map[string]string{"star": "subir_clausula"}, map[string]string{"star": "22.000.000"}},
		{"past grace stands down", squad(star),
			map[string]Policy{"star": booked(stamp(-RaiseGrace-time.Minute), 1e6)}, 10e6,
			map[string]string{"star": "cancelada"}, map[string]string{"star": "más de 2h"}},
		{"no longer mine", squad(merge(star, Row{"is_mine": false})),
			map[string]Policy{"star": booked(stamp(-time.Minute), 1e6)}, 10e6,
			map[string]string{"star": "ninguna"}, map[string]string{"star": "ya no es tuyo"}},
		{"no amount is no payment", squad(star),
			map[string]Policy{"star": {RaiseAt: stamp(-time.Minute)}}, 10e6,
			map[string]string{"star": "sin_limite"}, nil},
		{"cash for one: the one the eleven misses most pays", squad(sub, star),
			map[string]Policy{"star": booked(stamp(-time.Minute), 3e6),
				"sub": booked(stamp(-time.Minute), 3e6)}, 4e6,
			map[string]string{"star": "subir_clausula", "sub": "sin_saldo"},
			map[string]string{"sub": "antes va Rodri"}},
		{"a cheaper one behind still fits what is left", squad(sub, star),
			map[string]Policy{"star": booked(stamp(-time.Minute), 3e6),
				"sub": booked(stamp(-time.Minute), 1e6)}, 4e6,
			map[string]string{"star": "subir_clausula", "sub": "subir_clausula"},
			map[string]string{"sub": "quedarían 0"}},
		{"never into the red", squad(star),
			map[string]Policy{"star": booked(stamp(-time.Minute), 5e6)}, 4_999_999,
			map[string]string{"star": "sin_saldo"}, nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			plan := RaisePlan(test.players, test.armed, test.cash, now)
			got := map[string]Row{}
			for _, row := range plan {
				got[text(row["player_id"])] = row
			}
			if len(got) != len(test.want) {
				t.Fatalf("plan %v, want %v", plan, test.want)
			}
			for id, action := range test.want {
				if text(got[id]["action"]) != action {
					t.Errorf("%s: %s (%s), want %s", id, got[id]["action"], got[id]["why"], action)
				}
			}
			for id, fragment := range test.reason {
				if !strings.Contains(text(got[id]["why"]), fragment) {
					t.Errorf("%s: why %q lacks %q", id, got[id]["why"], fragment)
				}
			}
			if spent := Spent(plan); spent > test.cash {
				t.Errorf("spends %.0f of %.0f", spent, test.cash)
			}
		})
	}
}

func TestRaiseBookingIsClearedOnItsOwn(t *testing.T) {
	t.Parallel()
	at, pay := "2026-12-18T18:58:00+01:00", 1e6
	cases := []struct {
		name     string
		entry    Policy
		survives bool
	}{
		{"alone, the entry goes", Policy{ID: "7", RaiseAt: &at, RaiseAmount: &pay}, false},
		{"a shield beside it stays", Policy{ID: "7", RaiseAt: &at, RaiseAmount: &pay,
			Shield: true, ShieldAt: &at}, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			armed := map[string]Policy{"7": test.entry}
			if changed, err := clearOne(armed, "7", "raise"); err != nil || !changed {
				t.Fatalf("clearOne: %v %v", changed, err)
			}
			entry, kept := armed["7"]
			if kept != test.survives || entry.RaiseAt != nil || entry.RaiseAmount != nil {
				t.Errorf("entry %+v kept %v", entry, kept)
			}
		})
	}
}

func TestASoldPlayersRaiseIsForgotten(t *testing.T) {
	t.Parallel()
	at, pay := "2026-12-18T18:58:00+01:00", 1e6
	armed := map[string]Policy{
		"7": {ID: "7", Name: "Rodri", RaiseAt: &at, RaiseAmount: &pay},
		"8": {ID: "8", Name: "Pedri", RaiseAt: &at, RaiseAmount: &pay},
		"9": {ID: "9", Name: "Raided", Raid: true, MaxPay: &pay, RaiseAt: &at, RaiseAmount: &pay},
	}
	sold := Sold(map[string]bool{"7": false, "8": true, "9": false}, armed)
	if strings.Join(sold, ",") != "7,9" {
		t.Fatalf("Sold = %v", sold)
	}
	forget(armed, sold)
	if _, kept := armed["7"]; kept {
		t.Error("a sold player's booked raise survived")
	}
	if entry := armed["9"]; !entry.Raid || entry.RaiseAt != nil {
		t.Errorf("forget left %+v", entry)
	}
}
