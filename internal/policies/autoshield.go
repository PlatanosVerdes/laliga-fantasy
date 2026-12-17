package policies

import (
	"fmt"
	"sort"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

// ShieldRoom is what an automatic shield is judged against.
type ShieldRoom struct {
	Window  schedule.Window
	Known   bool
	Round   schedule.Round
	Used    int
	Richest float64
}

// Booking is one shield booked by hand that has not been bought yet.
type Booking struct {
	Name string
	At   time.Time
}

// Booked counts hand-booked shields whose hour passed unbought too: they keep their quota place.
func Booked(policies map[string]Policy, round schedule.Round) []Booking {
	out := []Booking{}
	for _, id := range SortedIDs(policies) {
		for _, stamp := range policies[id].ShieldTimes() {
			when, err := time.Parse(time.RFC3339, stamp)
			if err == nil && round.Contains(when) {
				out = append(out, Booking{Name: policies[id].Name, At: when})
			}
		}
	}
	return out
}

// One shield per cycle, lowest clause first: more rivals can pay it, and the next cycle judges the rest.
func AutoShieldPlan(players []Row, policies map[string]Policy, room ShieldRoom) []Row {
	actions := []Row{}
	candidates := []Row{}
	for _, player := range players {
		policy, armed := policies[text(player["id"])]
		if !armed || !policy.AutoShield || !truthy(player["is_mine"]) {
			continue
		}
		clause := number(player["clause"])
		row := Row{"player_id": text(player["id"]), "name": player["name"],
			"player_team_id": player["player_team_id"], "clause": clause, "auto_shield": true}
		wait := func(action, why string) {
			actions = append(actions, merge(row, Row{"action": action, "why": why}))
		}
		switch {
		case truthy(player["shielded"]):
			why := "ya blindado"
			if until := shortWhen(text(player["shielded_until"])); until != "" {
				why += " hasta " + until
			}
			wait("ninguna", why)
		case truthy(player["clause_locked"]) || !room.Window.Open:
			wait("esperando", holdingUp(player, &room.Window))
		case policy.Shield:
			wait("ninguna", "tiene un blindaje programado a mano")
		case clause <= 0:
			wait("ninguna", "no sé cuál es su cláusula")
		case clause > room.Richest:
			wait("ninguna", fmt.Sprintf("nadie puede pagar su cláusula de %s, el rival más rico "+
				"tiene %s", money(int64(clause)), money(int64(room.Richest))))
		case !room.Known:
			wait("esperando", "sin calendario no sé a qué jornada contaría el blindaje")
		default:
			candidates = append(candidates, row)
		}
	}

	left := schedule.ShieldsPerRound - room.Used - len(Booked(policies, room.Round))
	sort.SliceStable(candidates, func(i, j int) bool {
		return number(candidates[i]["clause"]) < number(candidates[j]["clause"])
	})
	for index, row := range candidates {
		switch {
		case left <= 0:
			actions = append(actions, merge(row, Row{"action": "sin_cupo",
				"why": fmt.Sprintf("sin cupo en la jornada %d", room.Round.Week)}))
		case index == 0:
			actions = append(actions, merge(row, Row{"action": "blindar",
				"why": "autoblindaje: su cláusula se puede pagar"}))
		default:
			actions = append(actions, merge(row, Row{"action": "esperando",
				"why": fmt.Sprintf("autoblindaje: antes va %s, de cláusula más baja",
					text(candidates[0]["name"]))}))
		}
	}
	return actions
}
