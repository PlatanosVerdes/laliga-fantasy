package render

import (
	"strings"
	"testing"
)

// Every tab with a view of its own has a section that names it.
func TestEveryTabHasItsSection(t *testing.T) {
	seen := map[string]bool{}
	for _, section := range decidingDocument().Views() {
		seen[section.Tab] = true
	}
	for _, tab := range ViewTabs {
		if !seen[tab] {
			t.Errorf("%s has no view", tab)
		}
	}
}

// A confirmed absence rings red with its badge, a doubt yellow.
func TestFacesWearTheStatusRing(t *testing.T) {
	health := func(player map[string]any) map[string]any {
		return RowPlayer(player)["health"].(map[string]any)
	}
	out := health(map[string]any{"id": "1", "name": "Pedri", "status": "injured",
		"absence": map[string]any{"kind": "lesionado", "reason": "Rotura"}})
	if out["ring"] != "out" || out["glyph"] != "cross" || out["reason"] != "Rotura" {
		t.Errorf("lesionado: %v", out)
	}
	doubt := health(map[string]any{"id": "2", "name": "Gavi", "status": "doubtful"})
	if doubt["ring"] != "doubt" || doubt["glyph"] != "" {
		t.Errorf("duda: %v", doubt)
	}
}

// The board answers who finishes where: ordered by the projected place, mine marked.
func TestMatchdayBoardOrdersByProjectedFinish(t *testing.T) {
	document := Document{Advice: map[string]any{"matchday": map[string]any{"week": 8.0,
		"live": true, "played": 2.0, "matches": 10.0, "managers": []any{
			map[string]any{"team_id": "a", "manager": "Ana", "points": 30.0, "points_rank": 1.0,
				"projection": 40.0, "projection_rank": 2.0, "to_come": 10.0, "waiting": 2.0},
			map[string]any{"team_id": "b", "manager": "Yo", "is_me": true, "points": 20.0,
				"points_rank": 2.0, "projection": 50.0, "projection_rank": 1.0, "to_come": 30.0,
				"waiting": 5.0, "waiting_names": []any{"Pedri"}},
		}}}}
	board := asJSON(document.boardBlock())
	if strings.Index(board, "Yo") > strings.Index(board, "Ana") {
		t.Error("el que acabaría primero va primero")
	}
	if !strings.Contains(board, "accent me") || !strings.Contains(board, "▲ 1") ||
		!strings.Contains(board, "Pedri") {
		t.Errorf("mi fila marcada, la subida y quién me queda: %s", board)
	}
	if week, place := document.myFinish(); week != 8 || place != 1 {
		t.Errorf("mi puesto previsto: J%d %dº", week, place)
	}
}

func TestLigaOpensWithTheMatchdayAsItStands(t *testing.T) {
	document := Document{Advice: map[string]any{"matchday": map[string]any{"week": 10.0,
		"live": true, "played": 4.0, "matches": 10.0, "in_play": 2.0, "managers": []any{
			map[string]any{"team_id": "a", "manager": "Ana", "points": 30.0, "points_rank": 2.0,
				"move": -1.0},
			map[string]any{"team_id": "b", "manager": "Yo", "is_me": true, "points": 41.0,
				"points_rank": 1.0, "move": 1.0},
		}}}}
	shells := document.leagueShells()
	if len(shells) == 0 || shells[0].View != "directo" {
		t.Fatalf("la jornada va primero en Liga: %+v", shells)
	}
	view := document.leagueViews()["directo"].(View)
	table := view.Main[0].Data.(LiveTable)
	if table.Week != 10 || table.InPlay != 2 || len(table.Rows) != 2 {
		t.Fatalf("table %+v", table)
	}
	if first := table.Rows[0]; first.Manager != "Yo" || !first.Me || first.Move != 1 || first.Points != 41 {
		t.Errorf("ordered by points so far, mine marked with its move: %+v", first)
	}
	if shells := (Document{}).leagueShells(); len(shells) > 0 && shells[0].View == "directo" {
		t.Error("sin jornada no hay sección")
	}
}

// Before the first kick-off and once the last match is over, Liga has no live section.
func TestLigaHasNoLiveSectionOutsideTheMatchday(t *testing.T) {
	managers := []any{map[string]any{"team_id": "a", "manager": "Ana", "points_rank": 1.0}}
	for name, matchday := range map[string]map[string]any{
		"before": {"week": 10.0, "live": true, "played": 0.0, "managers": managers},
		"after":  {"week": 10.0, "live": false, "played": 10.0, "managers": managers},
	} {
		document := Document{Advice: map[string]any{"matchday": matchday}}
		if document.liveBlock() != nil {
			t.Errorf("%s the matchday there is a live block", name)
		}
	}
}

// "Los mejores" is by xPts alone and says whether my reach gets to each one's price.
func TestRankingOpensWithTheBestAndTheirPrice(t *testing.T) {
	document := decidingDocument()
	star := map[string]any{"id": "99", "name": "Raphinha", "position": "DEL", "position_id": 4.0,
		"xpts": 9.5, "available": true, "owner": "Rival", "clause": 500_000_000.0}
	cheap := map[string]any{"id": "98", "name": "Barato", "position": "DEL", "position_id": 4.0,
		"xpts": 6.0, "available": true, "owner": "Rival", "clause": 1_000_000.0, "score": 9.0}
	html := asJSON(document.rankingView([]map[string]any{cheap}, []map[string]any{star, cheap}, nil))
	if strings.Index(html, "Los mejores") > strings.Index(html, "Chollos") {
		t.Error("los mejores van primero")
	}
	if !strings.Contains(html, "te faltan") || !strings.Contains(html, "te llega") {
		t.Errorf("el alcance frente a cada precio: %s", html)
	}
}

// Vender lists everyone not on sale, the bench before the eleven, with the hold rule disabling
// the sale and the standing listing shown as on.
func TestRestOfSquadPutsTheBenchFirstAndHonoursTheHoldRule(t *testing.T) {
	document := decidingDocument()
	squad := rows(document.Advice["squad"])
	squad[1]["sale_locked"], squad[1]["hold_until"] = true, "2999-01-04T10:00:00+02:00"
	document.Advice["squad"] = squad
	document.Plan = []map[string]any{{"player_id": "9", "name": "Portero", "action": "ninguna"}}
	block := document.restBlock()
	if rowOf(block, "7") != nil || rowOf(block, "13") != nil {
		t.Error("the ones already on sale do not belong here")
	}
	bench, eleven := headAt(block, "Fuera de tu once"), headAt(block, "En tu once")
	if bench < 0 || eleven < 0 || bench > eleven {
		t.Fatalf("the bench goes before the eleven: %+v", block.Rows)
	}
	if indexOf(block, "9") < eleven {
		t.Error("the keeper starts, so he is listed with the eleven")
	}
	rey := rowOf(block, "8")
	// The hold stops taking an offer, not listing him: the button works and a chip says when.
	if rey.Player["locked_until"] == nil || rey.Acts[0].Off || rey.Acts[0].Args["op"] != "sell_to_market" ||
		len(rey.Chips) == 0 || !strings.HasPrefix(rey.Chips[0].T, "acepta desde") {
		t.Errorf("a held player should be listable, with the day he can be sold: %+v", rey)
	}
	keeper := rowOf(block, "9")
	if keeper.Acts[0].Args["op"] != "sell_to_market" || keeper.Acts[1].Do != "always" ||
		keeper.Acts[1].Label != "● Siempre en mercado" {
		t.Errorf("the keeper can be sold and is always listed: %+v", keeper.Acts)
	}
}

// Each Comprar box holds every candidate in a scroll box, best for the eleven first; what cash
// cannot reach stays at the end, greyed out with what is missing and still open to a bid.
func TestBuyBoxesListEveryCandidate(t *testing.T) {
	document := decidingDocument()
	view := document.BuyData()
	if !view.Filters || view.Main[0].Scroll == 0 {
		t.Fatalf("every candidate in a scroll box under the filter bar: %+v", view.Main[0])
	}
	blob := asJSON(view)
	if strings.Index(blob, "Barato") > strings.Index(blob, "Caro") {
		t.Error("the one adding more goes first")
	}
	if !strings.Contains(blob, "+1.0M de margen") || !strings.Contains(blob, `"price":2000000`) {
		t.Error("margin to the ceiling and the price the filter reads")
	}
	if !strings.Contains(blob, `"⚠ te faltan 20.0M"`) || strings.Contains(blob, `"wrap":"te faltan`) {
		t.Error("an unreachable bid stays open and says what is missing")
	}
	document.MaxDebtPct = 30
	blob = asJSON(document.BuyData())
	if strings.Contains(blob, "te faltan") || !strings.Contains(blob, "⚠ en negativo") {
		t.Error("the allowed debt reaches it, with the warning about starting in the red")
	}
}

// Scheduled raids that stood down say so and can be called off; the order log follows them.
func TestStoodDownRaidsCanBeCancelledAndOrdersAreLogged(t *testing.T) {
	document := decidingDocument()
	document.Raids = []map[string]any{{"player_id": "2", "name": "El que subio",
		"owner": "tete", "clause": 30_000_000.0, "max_pay": 17_000_000.0, "action": "cancelada"}}
	document.Orders = []map[string]any{{"at": "2026-09-14T19:02:00Z", "player_id": "8",
		"player": "Fofana", "outcome": "pagada", "amount": 15_240_000.0}}
	blob := asJSON(document.plannedBlock())
	for _, want := range []string{`"do":"cancel_raid"`, `"t":"cancelada"`,
		"Historial de tus órdenes", "Fofana", "15.2M"} {
		if !strings.Contains(blob, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// futbolfantasy's role rides next to the starting odds, and a starter the editors moved down is
// flagged in his row and in Decidir.
func TestRoleChipAndTheDropWarning(t *testing.T) {
	document := decidingDocument()
	squad := rows(document.Advice["squad"])
	squad[6]["role"] = map[string]any{"key": "rotacion", "label": "Rotación", "change": "down",
		"note": "Pierde el puesto ante el nuevo fichaje."}
	squad[6]["start_probability"] = 60.0
	document.Advice["squad"] = squad
	rest := asJSON(document.restBlock())
	if !strings.Contains(rest, `"key":"rotacion"`) || !strings.Contains(rest, `"change":"down"`) {
		t.Errorf("the chip and the warning in my rows: %.400s", rest)
	}
	if aside := asJSON(document.elevenBlock()); !strings.Contains(aside, "Portero bajó a Rotación en su equipo") {
		t.Errorf("a starter moved down is a Decidir note: %.400s", aside)
	}
}

// A rival's risk chip opens who of mine his cash reaches, best first, with the top threats
// marked; when it reaches nobody it says what the cheapest clause is.
func TestReachListsWhoARivalCanPay(t *testing.T) {
	squad := []map[string]any{
		{"id": "1", "name": "Barato", "clause": 5_000_000.0, "xpts": 2.0},
		{"id": "2", "name": "Bueno", "clause": 9_000_000.0, "xpts": 6.0, "clause_locked": true,
			"clause_locked_until": "2999-01-01T19:00:00+02:00"},
		{"id": "3", "name": "Caro", "clause": 50_000_000.0, "xpts": 8.0},
	}
	reach := reachOf("Villaone", 10_000_000, squad, map[string]string{"2": "Villaone"})
	html := asJSON(reach)
	if reach.Title != "Al alcance de Villaone" || strings.Contains(html, "Caro") {
		t.Fatalf("only who his cash reaches: %s", html)
	}
	if strings.Index(html, "Bueno") > strings.Index(html, "Barato") || !strings.Contains(html, "amenaza") {
		t.Error("best first, the top threat marked")
	}
	none := reachOf("Pobre", 1_000_000, squad, nil)
	if none.Empty != "No le llega a ninguno: tu cláusula más barata es 5.0M." {
		t.Errorf("nobody reached: %+v", none)
	}
}

// Scheduled clausulazos sit in "Mis pujas en curso" as rows with their limit and a way out, and
// the box only says it is empty when there is nothing at all.
func TestScheduledRaidsAreRowsOfMyBids(t *testing.T) {
	document := decidingDocument()
	document.Raids = []map[string]any{{"player_id": "8", "name": "O. Rey", "owner": "tete",
		"clause": 25_000_000.0, "max_pay": 20_000_000.0, "action": "esperando"}}
	box := document.BuyData().Aside[0]
	blob := asJSON(box)
	for _, want := range []string{"≤ 20.0M", "cláusula 25.0M", "pasa tu límite", `"do":"cancel_raid"`} {
		if !strings.Contains(blob, want) {
			t.Errorf("missing %q in %s", want, blob)
		}
	}
	if len(box.Rows) == 0 {
		t.Error("with a raid scheduled the box is not empty, and the raid is a row")
	}
}

// Equipos lists you too, in your place of the table and marked, with no reach chip: what the
// rest's cash reaches is about your players, not theirs.
func TestEquiposIncludesYou(t *testing.T) {
	document := Document{Advice: map[string]any{"rivals": []any{
		map[string]any{"team_id": "1", "manager": "LILTEAM", "position": 1.0, "estimated_cash": 9e6},
		map[string]any{"team_id": "2", "manager": "PlatanosVerdes", "position": 2.0,
			"estimated_cash": 43e6, "is_me": true},
	}}}
	block := document.RivalsData().Main[0]
	if block.Title != "Equipos" || len(block.Rows) != 2 {
		t.Fatalf("block: %s %d rows", block.Title, len(block.Rows))
	}
	me := block.Rows[1]
	if me.Name != "PlatanosVerdes (tú)" || me.Tone != "accent me" || len(me.Chips) != 0 {
		t.Errorf("your row: %+v", me)
	}
}

// The reach chip counts the payable clauses and says how many more the popup it opens lists.
func TestReachChipAgreesWithItsPopup(t *testing.T) {
	document := Document{Advice: map[string]any{
		"rivals": []any{map[string]any{"team_id": "1", "manager": "LILTEAM",
			"estimated_cash": 10e6}},
		"squad": []any{
			map[string]any{"id": "a", "clause": 5e6},
			map[string]any{"id": "b", "clause": 6e6, "clause_locked": true},
			map[string]any{"id": "c", "clause": 7e6, "shielded": true},
			map[string]any{"id": "d", "clause": 20e6},
		}}}
	view := document.RivalsData()
	block := view.Main[0]
	if chip := block.Rows[0].Chips[0].T; chip != "llega a 1 (3 con bloqueadas)" {
		t.Errorf("chip = %q", chip)
	}
	if popup := block.Data.(map[string]Reach)["1"]; len(popup.Rows) != 3 {
		t.Errorf("popup rows = %d, want 3", len(popup.Rows))
	}
}

// The amount offered is the row's value; saying it again on a button pushed the name out of the
// narrow aside.
func TestMyOfferRowSaysTheAmountOnce(t *testing.T) {
	acts := ownBidActs(map[string]any{"id": "7", "name": "Kike Salas",
		"market": map[string]any{"market_id": "m1", "kind": "venta", "my_bid_id": "o1",
			"my_bid": 14_110_001.0}})
	if len(acts) != 1 || acts[0].Label != "Cambiar" {
		t.Errorf("acts = %+v, want one Cambiar, like a bid", acts)
	}
	if acts[0].Args["operation"] != "change_offer" || acts[0].Args["offer"] != "o1" {
		t.Errorf("Cambiar should change the offer o1: %+v", acts[0].Args)
	}
}

// A match put off with no new date keeps its original, past date in the feed: it reads "sin
// fecha" and goes last, while one already moved shows when it is played now.
func TestPostponedMatchesSayWhenTheyArePlayed(t *testing.T) {
	document := decidingDocument()
	document.Universe["schedule"] = []any{
		map[string]any{"week": 7.0, "state": 10.0, "kickoff": "2026-10-10T14:00:00+02:00",
			"local_id": "1", "visitor_id": "2", "local": "RAY", "visitor": "ATH"},
		map[string]any{"week": 7.0, "state": 1.0, "kickoff": "2026-10-21T20:00:00+02:00",
			"local_id": "3", "visitor_id": "2", "local": "LEV", "visitor": "ATH"},
	}
	block := document.comingBlock(9)
	if block == nil {
		t.Fatal("no block")
	}
	agenda := block.Data.(ComingAgenda)
	weeks := agenda.Weeks
	matches := weeks[0].Matches
	// The undated one has no day on the calendar; the moved one is on its new date.
	if len(agenda.Days) != 1 || agenda.Days[0].Date != "2026-10-21" || agenda.Days[0].Week != 7 {
		t.Errorf("calendar days: %+v", agenda.Days)
	}
	if weeks[0].Day != "" || len(matches) != 2 {
		t.Fatalf("postponed week: %+v", weeks[0])
	}
	if matches[0].Local != "LEV" || matches[0].Day != "mié 21 oct" || matches[0].Hour != "20:00" {
		t.Errorf("the rescheduled match should come first with its new date: %+v", matches[0])
	}
	if matches[1].Day != "sin fecha" || matches[1].Hour != "" {
		t.Errorf("the undated one should say so: %+v", matches[1])
	}
}

// A bid I already have stays changeable and withdrawable even when the price has run past what I can reach.
func TestBuyLineOutOfReachKeepsMyBid(t *testing.T) {
	document := Document{Advice: map[string]any{"budget": 1e6}}
	item := map[string]any{"id": "7", "name": "Kike Salas", "entry_cost": 20e6,
		"market": map[string]any{"market_id": "m1", "kind": "venta", "my_bid_id": "o1",
			"my_bid": 14e6}}
	line := document.buyLine(item, "oferta al dueño", 0, nil)
	if line.Tone != "dim" || len(line.Acts) != 1 || line.Acts[0].Label != "Tu oferta 14.0M" ||
		line.Acts[0].Args["operation"] != "change_offer" {
		t.Errorf("acts = %+v, want my offer as one button that changes it", line.Acts)
	}
	delete(mapOf(item["market"]), "my_bid_id")
	line = document.buyLine(item, "oferta al dueño", 0, nil)
	if len(line.Acts) != 1 || line.Acts[0].Off || line.Acts[0].Args["operation"] != "buy_offer" {
		t.Errorf("acts = %+v, want an offer that can still be sent", line.Acts)
	}
	item["clause"] = 20e6
	line = document.buyLine(item, "clausula", 0, &windowState{known: true, open: true})
	if len(line.Acts) != 1 || !line.Acts[0].Off {
		t.Errorf("acts = %+v, want a clause out of cash disabled", line.Acts)
	}
}

func TestMySquadRowsCarryTheStartingOdds(t *testing.T) {
	document := decidingDocument()
	squad := rows(document.Advice["squad"])
	squad[0]["start_probability"] = 72.4
	document.Advice["squad"] = squad
	for _, block := range document.MySquadData().Main {
		for _, row := range block.Rows {
			if row.Player == nil {
				continue
			}
			got, has := row.Player["start_probability"]
			if row.Player["id"] == text(squad[0]["id"]) && got != 72.0 {
				t.Errorf("rounded odds on his row: %v", got)
			}
			if row.Player["id"] != text(squad[0]["id"]) && has {
				t.Errorf("no odds invented for %v", row.Player["id"])
			}
		}
	}
}

func TestBookedRaisesListInPriorityOrder(t *testing.T) {
	t.Parallel()
	document := decidingDocument()
	document.Raises = []map[string]any{
		{"player_id": "9", "name": "Suplente", "amount": 1e6, "raise_at": "2026-12-18T18:58:00+01:00",
			"xi_drop": 0.5, "xpts": 6.0, "action": "sin_saldo", "why": "cuesta 1.000.000 y te quedan 0"},
		{"player_id": "8", "name": "Rodri", "amount": 3e6, "raise_at": "2026-12-18T18:58:00+01:00",
			"xi_drop": 4.0, "xpts": 9.0, "action": "esperando", "why": "la subo el vie 18/12 a las 18:58"},
	}
	blob := asJSON(document.raisesBlock())
	rodri, suplente := strings.Index(blob, "Rodri"), strings.Index(blob, "Suplente")
	if rodri < 0 || suplente < 0 || rodri > suplente {
		t.Errorf("not in priority order: %.600s", blob)
	}
	for _, want := range []string{"Subidas programadas", `"do":"cancel_raise"`, "3.0M", "te quedan 0"} {
		if !strings.Contains(blob, want) {
			t.Errorf("missing %q in %.600s", want, blob)
		}
	}
	if strings.Contains(blob, "·") {
		t.Errorf("a middle dot in the list: %.600s", blob)
	}
}
