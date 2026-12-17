package server

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/advice"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

// scheduleRaise books one clause raise on a player of yours: the amount typed is what will be paid.
func (s *Server) scheduleRaise(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		s.json(writer, http.StatusMethodNotAllowed, map[string]any{"error": "solo POST"})
		return
	}
	body := s.body(request)
	id := text(body["id"])
	amount, ok := amountOf(body["amount"])
	if id == "" || !ok || amount <= 0 {
		s.json(writer, http.StatusBadRequest, map[string]any{"error": "falta el id o el importe"})
		return
	}
	at := strings.TrimSpace(text(body["at"]))
	when, err := time.Parse(time.RFC3339, at)
	if err != nil {
		s.json(writer, http.StatusBadRequest, map[string]any{"error": "no entiendo esa fecha: " + at})
		return
	}
	if !when.After(time.Now()) {
		s.json(writer, http.StatusBadRequest,
			map[string]any{"error": "esa hora ya ha pasado: usa \"Ahora\""})
		return
	}
	stamp := when.Format(time.RFC3339)
	entry, err := policies.Open(s.profile()).Set(id, func(policy *policies.Policy) {
		policy.Name = text(body["name"])
		policy.RaiseAt, policy.RaiseAmount = &stamp, &amount
	})
	if err != nil {
		s.json(writer, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	slog.Info("raise scheduled", "player_id", id, "amount", int64(amount), "at", stamp)
	s.settle("raise")
	s.json(writer, http.StatusOK, entry)
}

// cancelRaise calls off a booked raise and leaves every other instruction on that player alone.
func (s *Server) cancelRaise(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		s.json(writer, http.StatusMethodNotAllowed, map[string]any{"error": "solo POST"})
		return
	}
	id := text(s.body(request)["id"])
	if id == "" {
		s.json(writer, http.StatusBadRequest, map[string]any{"error": "falta el id"})
		return
	}
	if err := policies.Open(s.profile()).Clear(id, "raise"); err != nil {
		s.json(writer, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	slog.Info("raise cancelled", "player_id", id)
	s.settle("raise")
	s.json(writer, http.StatusOK, map[string]any{"id": id, "raise": false})
}

// raiseActions is the raise button with the hour to suggest for booking it, and the booked raise
// with its cancel link. The hour is just before he becomes payable, or now when he already is.
func raiseActions(player map[string]any, policy policies.Policy, suggested int64, now time.Time,
	window func(time.Time) schedule.Window) []map[string]any {
	id := text(player["id"])
	actions := []map[string]any{}
	if policy.RaiseAt != nil {
		label := "Subida programada de " + thousands(int64(number(policy.RaiseAmount)))
		if when, err := time.Parse(time.RFC3339, *policy.RaiseAt); err == nil {
			label += " el " + when.Local().Format("02/01 15:04")
		}
		actions = append(actions,
			map[string]any{"op": "note", "kind": "note", "label": label, "deadline": *policy.RaiseAt},
			map[string]any{"op": "cancel_raise", "kind": "prompt", "danger": true,
				"label": "Cancelar la subida", "player_id": id, "at": *policy.RaiseAt})
	}
	exposed, because := schedule.FirstPayable(now, stampTime(player["clause_locked_until"]),
		stampTime(player["shielded_until"]), window)
	action := map[string]any{"op": "raise_clause", "label": "Subir cláusula", "kind": "amount",
		"player_team_id": player["player_team_id"], "suggested": suggested,
		"safe_margin": advice.SafeMargin,
		"exposed":     exposed.Format(time.RFC3339), "because": because, "at": ""}
	if at := exposed.Add(-policies.RaiseLead); at.After(now) {
		action["at"] = at.Format(time.RFC3339)
	}
	return append(actions, action)
}

func stampTime(value any) time.Time {
	when, err := time.Parse(time.RFC3339, text(value))
	if err != nil {
		return time.Time{}
	}
	return when
}
