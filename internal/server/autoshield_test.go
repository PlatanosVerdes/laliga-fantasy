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

// The switch arms and drops only itself: a shield booked by hand on him survives both.
func TestAutoShieldSwitch(t *testing.T) {
	t.Parallel()
	profile := tempProfile(t)
	s := &Server{opts: Options{Profile: profile}}
	at := "2026-12-19T16:15:00+01:00"
	if _, err := policies.Open(profile()).BookShield("7", "Rodri", at); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		body string
		want bool
	}{
		{`{"id":"7","name":"Rodri","on":true}`, true},
		{`{"id":"7","name":"Rodri","on":false}`, false},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/autoshield", strings.NewReader(step.body))
		recorder := httptest.NewRecorder()
		s.autoShield(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", step.body, recorder.Code, recorder.Body)
		}
		armed, err := policies.Open(profile()).Load()
		if err != nil {
			t.Fatal(err)
		}
		if armed["7"].AutoShield != step.want || len(armed["7"].ShieldTimes()) != 1 {
			t.Errorf("%s: stored %+v", step.body, armed["7"])
		}
	}
}

func TestAutoShieldActionCarriesThePlan(t *testing.T) {
	t.Parallel()
	rows := []map[string]any{{"id": "7", "name": "Rodri", "is_mine": true, "clause": 9e6}}
	room := func(time.Time) policies.ShieldRoom {
		return policies.ShieldRoom{Window: schedule.Window{Open: true}, Known: true, Richest: 1e6}
	}
	off := autoShieldAction("7", rows, map[string]policies.Policy{}, room)
	if off["on"] != false || off["status"] != nil {
		t.Errorf("off: %v", off)
	}
	on := autoShieldAction("7", rows, map[string]policies.Policy{"7": {AutoShield: true}}, room)
	if on["on"] != true || !strings.Contains(text(on["status"]), "nadie puede pagar") {
		t.Errorf("on: %v", on)
	}
}
