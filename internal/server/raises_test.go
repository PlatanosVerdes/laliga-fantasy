package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

func TestScheduleRaiseEndpoint(t *testing.T) {
	t.Parallel()
	later := time.Now().Add(time.Hour).Format(time.RFC3339)
	earlier := time.Now().Add(-time.Hour).Format(time.RFC3339)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"books it", `{"id":"7","name":"Rodri","amount":1500000,"at":"` + later + `"}`, http.StatusOK},
		{"no amount", `{"id":"7","at":"` + later + `"}`, http.StatusBadRequest},
		{"a past hour", `{"id":"7","amount":1000,"at":"` + earlier + `"}`, http.StatusBadRequest},
		{"no hour", `{"id":"7","amount":1000}`, http.StatusBadRequest},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			profile := tempProfile(t)
			s := &Server{opts: Options{Profile: profile}}
			recorder := httptest.NewRecorder()
			s.scheduleRaise(recorder, httptest.NewRequest(http.MethodPost, "/api/raise/schedule",
				strings.NewReader(test.body)))
			if recorder.Code != test.status {
				t.Fatalf("status %d %s, want %d", recorder.Code, recorder.Body, test.status)
			}
			armed, err := policies.Open(profile()).Load()
			if err != nil {
				t.Fatal(err)
			}
			booked := armed["7"].RaiseAt != nil
			if booked != (test.status == http.StatusOK) {
				t.Errorf("stored %+v", armed["7"])
			}
			if booked && (*armed["7"].RaiseAmount != 1_500_000 || armed["7"].Name != "Rodri") {
				t.Errorf("stored %+v", armed["7"])
			}
		})
	}
}

func TestCancelRaiseKeepsTheShield(t *testing.T) {
	t.Parallel()
	profile := tempProfile(t)
	s := &Server{opts: Options{Profile: profile}}
	at, pay := "2026-12-19T16:15:00+01:00", 1e6
	store := policies.Open(profile())
	if _, err := store.BookShield("7", "Rodri", at); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set("7", func(policy *policies.Policy) {
		policy.RaiseAt, policy.RaiseAmount = &at, &pay
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	s.cancelRaise(recorder, httptest.NewRequest(http.MethodPost, "/api/raise/cancel",
		strings.NewReader(`{"id":"7"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d %s", recorder.Code, recorder.Body)
	}
	armed, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if armed["7"].RaiseAt != nil || len(armed["7"].ShieldTimes()) != 1 {
		t.Errorf("stored %+v", armed["7"])
	}
}

func TestRaiseActionsSuggestTheHourBeforeHeIsPayable(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	open := func(time.Time) schedule.Window { return schedule.Window{Open: true} }
	unlock := now.Add(7 * time.Hour).Format(time.RFC3339)
	booked, pay := now.Add(6*time.Hour).Format(time.RFC3339), 2e6
	cases := []struct {
		name    string
		player  map[string]any
		policy  policies.Policy
		at      string
		because string
		notes   int
	}{
		{"payable now suggests now", map[string]any{"id": "7"}, policies.Policy{}, "", "", 0},
		{"two minutes before his clause unlocks",
			map[string]any{"id": "7", "clause_locked_until": unlock}, policies.Policy{},
			now.Add(7*time.Hour - policies.RaiseLead).Format(time.RFC3339), "lock", 0},
		{"a booked raise shows with its cancel link", map[string]any{"id": "7"},
			policies.Policy{RaiseAt: &booked, RaiseAmount: &pay}, "", "", 2},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			actions := raiseActions(test.player, test.policy, 0, now, open)
			if len(actions) != test.notes+1 {
				t.Fatalf("actions %v", actions)
			}
			raise := actions[len(actions)-1]
			if raise["op"] != "raise_clause" || raise["at"] != test.at || raise["because"] != test.because {
				t.Errorf("raise %v, want at %q because %q", raise, test.at, test.because)
			}
			if test.notes > 0 && (!strings.HasPrefix(text(actions[0]["label"]), "Subida programada de 2.000.000 el ") ||
				actions[1]["op"] != "cancel_raise") {
				t.Errorf("booked %v", actions[:2])
			}
		})
	}
}
