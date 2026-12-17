package policies

import (
	"fmt"
	"sort"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/advice"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/writes"
)

// RaiseGrace is how long after its hour a booked raise may still be paid, for the same reason
// as ShieldGrace: a missed cycle is recoverable, a booking days old is aimed at another day.
const RaiseGrace = ShieldGrace

// RaiseLead is how long before he becomes payable the page suggests booking the raise.
const RaiseLead = 2 * time.Minute

// RaisePlan pays raises due together by importance to the eleven, then xPts, while the balance lasts.
func RaisePlan(players []Row, policies map[string]Policy, cash float64, now time.Time) []Row {
	var mine []Row
	booked := false
	for _, player := range players {
		if truthy(player["is_mine"]) {
			mine = append(mine, player)
		}
		booked = booked || policies[text(player["id"])].RaiseAt != nil
	}
	if !booked {
		return []Row{}
	}
	drops := advice.ElevenDrops(mine)

	actions, queue := []Row{}, []Row{}
	for _, player := range players {
		id := text(player["id"])
		policy, armed := policies[id]
		if !armed || policy.RaiseAt == nil {
			continue
		}
		amount := int64(number(policy.RaiseAmount))
		row := Row{"player_id": id, "name": player["name"],
			"player_team_id": player["player_team_id"], "amount": amount,
			"raise_at": *policy.RaiseAt, "clause": number(player["clause"]),
			"xi_drop": drops[id], "xpts": number(player["xpts"])}
		when, hasHour := parseStamp(policy.RaiseAt)
		stand := func(action, why string) { actions = append(actions, merge(row, Row{"action": action, "why": why})) }
		switch {
		case !truthy(player["is_mine"]):
			stand("ninguna", "ya no es tuyo, no hay cláusula que subir")
		case amount <= 0:
			stand("sin_limite", "no tiene importe: no pago solo sin una cantidad escrita")
		case !hasHour:
			stand("cancelada", "no tiene hora")
		case now.Before(when):
			stand("esperando", "la subo "+shortWhen(*policy.RaiseAt))
		case now.Sub(when) > RaiseGrace:
			stand("cancelada", fmt.Sprintf("su hora era %s y ya pasaron más de %.0fh",
				shortWhen(*policy.RaiseAt), RaiseGrace.Hours()))
		default:
			queue = append(queue, row)
		}
	}
	ByImportance(queue)
	return append(actions, spendAlong(queue, cash, "subir_clausula", func(row Row, left float64) string {
		return fmt.Sprintf("le tocaba %s; su cláusula pasa a %s y quedarían %s",
			shortWhen(text(row["raise_at"])),
			money(int64(number(row["clause"]))+writes.ClauseFactor*int64(number(row["amount"]))),
			money(int64(left)))
	})...)
}

// ByImportance orders raise rows by what losing the player costs the eleven, then by xPts.
func ByImportance(rows []Row) {
	sort.SliceStable(rows, func(one, two int) bool {
		left, right := number(rows[one]["xi_drop"]), number(rows[two]["xi_drop"])
		if left != right {
			return left > right
		}
		return number(rows[one]["xpts"]) > number(rows[two]["xpts"])
	})
}

// Spent is what the ready actions of a plan will pay out of the balance.
func Spent(actions []Row) float64 {
	total := 0.0
	for _, action := range actions {
		if writes.Spends[Doable[text(action["action"])]] {
			total += number(action["amount"])
		}
	}
	return total
}
