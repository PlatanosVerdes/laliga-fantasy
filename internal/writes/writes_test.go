package writes

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/api/apitest"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
)

func guard(t *testing.T, cash int64) *Guard {
	t.Helper()
	return guardOf(apitest.New(t).Member("a", "L", "T"), cash)
}

func guardOf(member *api.Member, cash int64) *Guard {
	g := NewGuard(member)
	g.Cash = func(string) (int64, error) { return cash, nil }
	g.Squad = func() *Squad {
		return &Squad{Slots: map[string]bool{"PT": true, "slot": true},
			Listings: map[string]bool{"M": true}}
	}
	return g
}

func memberIn(t *testing.T, league, team string) *api.Member {
	t.Helper()
	return apitest.New(t).Member("a", league, team)
}

func bidArgs(amount int64) Args {
	return Args{MarketID: "M", Amount: amount}
}

func TestTokenIsSingleUse(t *testing.T) {
	// The whole point of the two-step guard: a double click, a retry or a replayed request
	// must not bid twice.
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 2_000_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := g.Confirm(summary.Token, true, true); err != nil {
		t.Fatalf("la primera confirmacion deberia valer: %v", err)
	}
	if _, err := g.Confirm(summary.Token, true, true); err == nil {
		t.Fatal("el mismo token ha valido dos veces")
	}
}

func TestATokenIsConfirmedOnlyByWhoPreparedIt(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.PrepareFor("session-a", "bid", bidArgs(1_000_000),
		Player{Name: "X", IdealBid: 2_000_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	for _, other := range []string{"session-b", ""} {
		if _, err := g.ConfirmFor(other, summary.Token, true, true); err == nil {
			t.Fatalf("%q confirmed a token prepared by session-a", other)
		}
	}
	if _, err := g.ConfirmFor("session-a", summary.Token, true, true); err != nil {
		t.Fatalf("the session that prepared it was refused: %v", err)
	}
}

func TestTokenExpires(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 2_000_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	// Reach in and age it rather than sleep for two minutes.
	g.mu.Lock()
	entry := g.tokens[summary.Token]
	entry.created = time.Now().Add(-PrepareTTL - time.Second)
	g.tokens[summary.Token] = entry
	g.mu.Unlock()

	if _, err := g.Confirm(summary.Token, true, true); err == nil {
		t.Fatal("un token caducado deberia rechazarse")
	}
}

func TestReadOnlyRefusesBothSteps(t *testing.T) {
	g := guard(t, 50_000_000)
	if _, err := g.Prepare("bid", bidArgs(1_000_000), Player{}, false); !errors.Is(err, ErrDisabled) {
		t.Fatalf("prepare en solo lectura deberia negarse, dio %v", err)
	}
	// And confirm on its own, in case a token survived a restart into read-only.
	if _, err := g.Confirm("cualquiera", false, true); !errors.Is(err, ErrDisabled) {
		t.Fatalf("confirm en solo lectura deberia negarse, dio %v", err)
	}
}

func TestBidBelowTheFloorIsRefused(t *testing.T) {
	g := guard(t, 50_000_000)
	_, err := g.Prepare("bid", bidArgs(900_000), Player{Name: "X", MinBid: 1_000_000}, true)
	if err == nil {
		t.Fatal("una puja por debajo del minimo deberia rechazarse")
	}
	if !strings.Contains(err.Error(), "1.000.000") {
		t.Fatalf("el motivo deberia decir el minimo con separadores: %v", err)
	}
}

// Going into the red is the person's call; the automatic writes never make it for them.
func TestABidAboveCashWarnsAPersonAndStopsTheAutomaticWrites(t *testing.T) {
	g := guard(t, 1_000_000)
	summary, err := g.Prepare("bid", bidArgs(2_000_000), Player{Name: "X"}, true)
	if err != nil {
		t.Fatalf("a person's bid over the balance was refused: %v", err)
	}
	if !strings.Contains(strings.Join(summary.Warnings, " "), "te quedas en -1.000.000") {
		t.Errorf("warnings %v do not say where the balance ends", summary.Warnings)
	}
	if _, err := g.Automatic("bid", bidArgs(2_000_000), Player{Name: "X"}, true); err == nil {
		t.Error("an automatic bid went over the balance")
	}
	if _, err := g.Prepare("pay_clause", Args{PlayerTeamID: "3", Amount: 2_000_000},
		Player{Name: "X", Owner: "R"}, true); err == nil {
		t.Error("a clause was paid on debt")
	}
}

func TestBidAboveTheProfitableCeilingOnlyWarns(t *testing.T) {
	// A warning, not a refusal: paying over the odds is a decision, not a mistake.
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("bid", bidArgs(3_000_000),
		Player{Name: "X", IdealBid: 2_000_000}, true)
	if err != nil {
		t.Fatalf("deberia dejarte, avisando: %v", err)
	}
	if len(summary.Warnings) == 0 {
		t.Fatal("deberia haber avisado de que pasa el techo rentable")
	}
}

func TestNoProfitabilityAtAllStillWarns(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X"}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	found := false
	for _, warning := range summary.Warnings {
		if strings.Contains(warning, "rentabilidad") {
			found = true
		}
	}
	if !found {
		t.Fatalf("sin techo rentable deberia decirlo: %v", summary.Warnings)
	}
}

func TestPayingLessThanTheClauseIsRefused(t *testing.T) {
	g := guard(t, 50_000_000)
	args := Args{PlayerTeamID: "PT", Amount: 9_000_000}
	if _, err := g.Prepare("pay_clause", args, Player{Name: "X", Clause: 10_000_000}, true); err == nil {
		t.Fatal("pagar por debajo de la clausula deberia rechazarse")
	}
}

// The summary can sit open for two minutes; a window that closes meanwhile stops the payment.
func TestConfirmChecksAgain(t *testing.T) {
	g := guard(t, 50_000_000)
	window := &Window{Open: true}
	g.Clauses = func() *Window { return window }
	args := Args{PlayerTeamID: "PT", Amount: 10_000_000}
	summary, err := g.Prepare("pay_clause", args, Player{Name: "X", Clause: 10_000_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	window = &Window{Open: false}
	if _, err := g.Confirm(summary.Token, true, true); err == nil {
		t.Fatal("con la ventana cerrada al confirmar deberia rechazarse")
	}
}

// The 400 the API answers to playerId "" is unreadable; refusing it here says which field is
// missing, and a listing priced at zero is not a listing.
func TestListingWithoutSlotOrPriceIsRefused(t *testing.T) {
	g := guard(t, 50_000_000)
	if _, err := g.Prepare("sell_to_market",
		Args{Amount: 9_000_000}, Player{Name: "X"}, true); err == nil {
		t.Error("poner en venta sin la ficha de la plantilla deberia rechazarse")
	}
	if _, err := g.Prepare("sell_to_market",
		Args{PlayerTeamID: "PT"}, Player{Name: "X"}, true); err == nil {
		t.Error("poner en venta a cero deberia rechazarse")
	}
	if _, err := g.Prepare("pay_clause",
		Args{Amount: 1_000_000}, Player{Name: "X"}, true); err == nil {
		t.Error("pagar una clausula sin la ficha deberia rechazarse")
	}
}

func TestAcceptingBelowMarketValueWarns(t *testing.T) {
	g := guard(t, 0)
	args := Args{MarketID: "M", OfferID: "O", Amount: 8_000_000}
	summary, err := g.Prepare("accept_offer", args,
		Player{Name: "X", Value: 10_000_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if len(summary.Warnings) == 0 {
		t.Fatal("aceptar un 20%% por debajo del valor deberia avisar")
	}
}

func TestCashMovesInTheRightDirection(t *testing.T) {
	// A bid takes money out, accepting an offer brings it in. Getting this backwards would
	// make the confirmation dialog lie about the consequence.
	g := guard(t, 10_000_000)
	bid, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 5_000_000}, true)
	if err != nil {
		t.Fatalf("prepare bid: %v", err)
	}
	if bid.CashAfter == nil || *bid.CashAfter != 9_000_000 {
		t.Fatalf("una puja deberia dejar 9.000.000, dice %v", bid.CashAfter)
	}

	args := Args{MarketID: "M", OfferID: "O", Amount: 2_000_000}
	sale, err := g.Prepare("accept_offer", args, Player{Name: "X", Value: 2_000_000}, true)
	if err != nil {
		t.Fatalf("prepare accept: %v", err)
	}
	if sale.CashAfter == nil || *sale.CashAfter != 12_000_000 {
		t.Fatalf("aceptar deberia dejar 12.000.000, dice %v", sale.CashAfter)
	}
}

func TestDryRunReturnsTheCallAndSendsNothing(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("sell_to_market",
		Args{PlayerTeamID: "PT", Amount: 5_000_000},
		Player{Name: "X"}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	answer, err := g.Confirm(summary.Token, true, true)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	call, ok := answer["call"].(Call)
	if !ok {
		t.Fatalf("el ensayo en seco deberia devolver la peticion: %v", answer)
	}
	// The slot id, not the player id: sending the player id answers 500.
	if call.Body["playerId"] != "PT" {
		t.Fatalf("deberia viajar el id de hueco de plantilla: %v", call.Body)
	}
	if answer["dry_run"] != true {
		t.Fatal("deberia marcarse como ensayo")
	}
}

func TestEveryOperationDeclaresItsEffects(t *testing.T) {
	// A write that invalidates nothing leaves the page describing a world that no longer
	// exists, which is how the squad stayed stale for half an hour after a sale.
	for name, spec := range Operations {
		if len(spec.Effects) == 0 {
			t.Errorf("%s no declara que caches invalida", name)
		}
		if spec.Label == "" {
			t.Errorf("%s no tiene etiqueta para la confirmacion", name)
		}
	}
}

// An unattended write with no readable balance is a write with no limit: it must not happen.
func TestAutomaticRefusesToSpendWithoutABalance(t *testing.T) {
	blind := guard(t, 0)
	blind.Cash = func(string) (int64, error) { return 0, errors.New("money 503") }

	args := Args{PlayerTeamID: "3", Amount: 5_000_000}
	_, err := blind.Automatic("pay_clause", args, Player{Name: "Youssef",
		Clause: 5_000_000}, true)
	if err == nil {
		t.Fatal("pagar una clausula sin poder leer el saldo deberia rechazarse")
	}
	if !strings.Contains(err.Error(), "saldo") {
		t.Errorf("el motivo deberia hablar del saldo, dijo %q", err.Error())
	}
}

// The claim was captured once, from the phone, and nothing else documents it: the path stops at
// the league and the team travels in the body. Getting either wrong is a 404 or a 400, and there
// is no second capture to compare against.
func TestClaimDailyRewardCallShape(t *testing.T) {
	call, err := Build("claim_daily_reward", memberIn(t, "018012894", "38126981"), Args{})
	if err != nil {
		t.Fatal(err)
	}
	if call.Method != "POST" {
		t.Errorf("metodo %q, la captura dice POST", call.Method)
	}
	want := "/v1/competition/1/league/018012894/team/daily-reward"
	if call.Path != want {
		t.Errorf("ruta %q, esperaba %q", call.Path, want)
	}
	body := call.Body
	if body["teamId"] != "38126981" {
		t.Errorf("el equipo viaja en el cuerpo: %v", body["teamId"])
	}
	if body["rewardedAdType"] != "dailyreward" || body["rewardedAd"] != 1 {
		t.Errorf("el anuncio va como bandera: %v", body)
	}
}

// Raising a clause is the one operation whose amount is not what changes: you pay an amount and
// the clause goes up by twice it. Both numbers have to be in the confirmation, and the balance
// has to come down, which it did not.
func TestRaiseClauseSaysWhatTheClauseBecomes(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("raise_clause",
		Args{PlayerTeamID: "slot", Amount: 4_656_624},
		Player{Name: "Ferran Jutglà", Value: 9_313_248, Clause: 15_192_896}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if summary.Clause != 15_192_896 {
		t.Errorf("clause = %d, want the current one", summary.Clause)
	}
	// 15.192.896 + 2 × 4.656.624
	if want := int64(24_506_144); summary.NewClause != want {
		t.Errorf("new clause = %d, want %d", summary.NewClause, want)
	}
	if summary.CashAfter == nil || *summary.CashAfter != 45_343_376 {
		t.Errorf("cash after = %v, want the balance minus what you pay", summary.CashAfter)
	}
}

// The factor lives in one place, and the call carries it.
func TestRaiseClauseCallCarriesTheFactor(t *testing.T) {
	call, err := Build("raise_clause", memberIn(t, "L", "T"),
		Args{PlayerTeamID: "slot", Amount: 1_000})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if call.Body["factor"] != ClauseFactor {
		t.Errorf("factor = %v, want %d", call.Body["factor"], ClauseFactor)
	}
	if call.Body["valueToIncrease"] != int64(2_000) {
		t.Errorf("valueToIncrease = %v, want what the clause gains", call.Body["valueToIncrease"])
	}
}

// The shield is addressed by the slot, like a clause: sending the player's own id comes back
// 404 and looks like the route is wrong.
func TestShieldGoesByTheSlot(t *testing.T) {
	call, err := Build("shield_player", memberIn(t, "L", "T"), Args{PlayerTeamID: "slot"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if call.Method != http.MethodPut {
		t.Errorf("method = %s, want PUT: the other verbs answer 405", call.Method)
	}
	if call.Body["playerId"] != "slot" {
		t.Errorf("playerId = %v, want the slot id", call.Body["playerId"])
	}
	if call.Body["rewardedAd"] != 1 || call.Body["rewardedAdType"] != "Blindaje" {
		t.Errorf("el anuncio va como bandera: %v", call.Body)
	}
}

// A live shield cannot be bought over: the advert would be spent for nothing.
func TestShieldRefusedWhileOneHolds(t *testing.T) {
	g := guard(t, 50_000_000)
	_, err := g.Prepare("shield_player", Args{PlayerTeamID: "slot"},
		Player{Name: "M. Dituro", Shielded: true,
			ShieldedUntil: "2026-09-05T17:46:36+02:00"}, true)
	if err == nil {
		t.Fatal("un blindaje vivo tiene que rechazarse")
	}
	if !strings.Contains(err.Error(), "05/09 17:46") {
		t.Errorf("la negativa tiene que decir hasta cuando: %v", err)
	}
}

// The confirmation says what the balance becomes, and for money coming in that is the point of
// the figure: a listing does not pay today, it pays if somebody buys, and the page labels it
// with that condition.
func TestSummarySaysWhereTheBalanceEndsUp(t *testing.T) {
	g := guard(t, 10_000_000)
	paying, err := g.Prepare("pay_clause",
		Args{PlayerTeamID: "slot", Amount: 1_725_981},
		Player{Name: "Raúl"}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if paying.CashAfter == nil || *paying.CashAfter != 8_274_019 {
		t.Errorf("pagar una clausula resta: %v", paying.CashAfter)
	}

	listing, err := g.Prepare("sell_to_market",
		Args{PlayerTeamID: "slot", Amount: 11_020_000},
		Player{Name: "Tárrega", Value: 11_020_000}, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if listing.CashAfter == nil || *listing.CashAfter != 21_020_000 {
		t.Errorf("ponerlo en venta suma si te lo compran: %v", listing.CashAfter)
	}
}

// The star travels the way the app sends it: the player as a number, the side it lands on.
func TestFavouriteIsTheAppsCall(t *testing.T) {
	call, err := Build("favourite", memberIn(t, "L", "38126981"),
		Args{PlayerID: "2541", Favourite: true})
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(call.Body)
	if call.Method != "POST" || call.Path != "/v1/competition/1/teams/38126981/favourite-players" ||
		string(blob) != `{"favourite":true,"player":2541}` {
		t.Errorf("not the app's call: %s %s %s", call.Method, call.Path, blob)
	}
}

// An offer for a player I never listed has no market id, and the reply route needs one.
func TestAnOfferWithoutAListingIsAnsweredInTheApp(t *testing.T) {
	for _, name := range []string{"accept_offer", "decline_offer"} {
		if _, err := check(name, Args{OfferID: "1"}, Player{Available: true}, nil, nil); err == nil {
			t.Errorf("%s without a market id went through", name)
		}
	}
}

func TestARehearsedWriteIsNotSent(t *testing.T) {
	laliga := apitest.New(t)
	g := guardOf(laliga.Member("a", "L", "T"), 0)
	g.Rehearsal = true
	if _, err := g.Automatic("decline_offer", Args{MarketID: "M", OfferID: "3"}, Player{},
		true); err != nil {
		t.Errorf("a rehearsed write failed, so it tried to send: %v", err)
	}
	if writes := laliga.Writes(); len(writes) != 0 {
		t.Errorf("a rehearsed write reached LaLiga: %+v", writes)
	}
}

// Selling is taking an offer: during the hold a fit player may be listed, not sold.
func TestTheHoldStopsTakingAnOfferNotListing(t *testing.T) {
	held := Player{Name: "Sierra", SaleLocked: true, Available: true, HoldUntil: "2026-10-15T21:01:00+02:00"}
	warnings, err := check("sell_to_market", Args{PlayerTeamID: "slot", Amount: 1}, held, nil, nil)
	if err != nil || len(warnings) == 0 {
		t.Errorf("listing in the hold: err %v, warnings %v; want allowed with a warning", err, warnings)
	}
	if _, err := check("accept_offer", Args{MarketID: "m", OfferID: "o"}, held, nil, nil); err == nil {
		t.Error("an offer was taken during the hold")
	}
	held.Available = false
	if _, err := check("accept_offer", Args{MarketID: "m", OfferID: "o"}, held, nil, nil); err != nil {
		t.Errorf("an injured player in his hold is the rule's exception: %v", err)
	}
}

// Cancelling a bid without its id sent DELETE .../bid//cancel and left the bid live.
func TestABidIsNeverCancelledWithoutItsID(t *testing.T) {
	for _, name := range []string{"cancel_bid", "modify_bid"} {
		if _, err := check(name, Args{MarketID: "m", Amount: 1}, Player{}, nil, nil); err == nil {
			t.Errorf("%s without a bid id went through", name)
		}
	}
}

// A bid may use the league's debt room, minus what other live bids already hold: the same limit
// the page offers, so two bids that both win cannot break the cap together.
func TestABidFitsCashPlusDebtRoomMinusOtherBids(t *testing.T) {
	cash := int64(10_000_000)
	who := Player{DebtRoom: 5_000_000, Committed: 9_000_000}
	if !short("bid", 7_000_000, &cash, who) {
		t.Error("a bid over cash + debt room - committed fits")
	}
	if _, err := check("bid", Args{MarketID: "m", Amount: 6_000_000}, who, &cash, nil); err != nil {
		t.Errorf("a bid within the limit was refused: %v", err)
	}
}

// Changing an offer is two calls in order: the old one withdrawn, then the new one sent. When
// LaLiga refuses the second, the message must say there is no offer left at all.
func TestChangingAnOfferWithdrawsThenOffers(t *testing.T) {
	laliga := apitest.New(t)
	refuseNew := false
	laliga.Handle("POST /api/v1/competition/1/league/L/market/M/offer",
		func(writer http.ResponseWriter, _ *http.Request) {
			if refuseNew {
				http.Error(writer, "bad request", http.StatusBadRequest)
			}
		})
	member := laliga.Member("a", "L", "T")
	args := Args{MarketID: "M", OfferID: "old", Amount: 16_200_000}
	who := Player{Name: "Kike Salas", MyBidID: "old", MyBid: 15_700_000}

	for _, refuse := range []bool{false, true} {
		refuseNew = refuse
		before := len(laliga.Writes())
		g := guardOf(member, 28_000_000)
		summary, err := g.Prepare("change_offer", args, who, true)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		_, err = g.Confirm(summary.Token, true, false)
		var calls []string
		for _, call := range laliga.Writes()[before:] {
			calls = append(calls, call.Method+" "+strings.TrimPrefix(call.Path, "/api"))
		}
		want := []string{"DELETE /v1/competition/1/league/L/market/M/offer/old/cancel",
			"POST /v1/competition/1/league/L/market/M/offer"}
		if strings.Join(calls, " | ") != strings.Join(want, " | ") {
			t.Errorf("calls = %v, want %v", calls, want)
		}
		if refuse && (err == nil || !strings.Contains(err.Error(), "ninguna oferta")) {
			t.Errorf("a refused new offer should say none is left: %v", err)
		}
		if !refuse && err != nil {
			t.Errorf("confirm: %v", err)
		}
	}
}

// The same amount again is not a change: it would withdraw and resend for nothing.
func TestChangingAnOfferToTheSameAmountIsRefused(t *testing.T) {
	_, err := check("change_offer", Args{OfferID: "old", Amount: 15_700_000},
		Player{MyBid: 15_700_000}, nil, nil)
	if err == nil {
		t.Error("the same amount went through")
	}
}

// While the first build is on its way nothing acts: not a click, not a token prepared before it,
// not an instruction firing unattended. And the refusal says why, in the words the page shows.
func TestNothingActsWhileTheLeagueLoads(t *testing.T) {
	g := guard(t, 50_000_000)
	summary, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 2_000_000}, true)
	if err != nil {
		t.Fatalf("prepare before loading: %v", err)
	}
	loading := true
	g.Loading = func() bool { return loading }

	if _, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 2_000_000},
		true); !errors.Is(err, ErrLoading) {
		t.Errorf("prepare while loading: %v", err)
	}
	if _, err := g.Confirm(summary.Token, true, true); !errors.Is(err, ErrLoading) {
		t.Errorf("confirm while loading: %v", err)
	}
	if _, err := g.Do("favourite", Args{PlayerID: "1", Favourite: true},
		Player{Name: "X"}, true); !errors.Is(err, ErrLoading) {
		t.Errorf("a one-step write while loading: %v", err)
	}
	for _, operation := range []string{"pay_clause", "shield_player", "accept_offer",
		"claim_daily_reward", "save_lineup"} {
		if _, err := g.Automatic(operation, Args{PlayerTeamID: "3",
			Amount: 1_000_000}, Player{Name: "X", Clause: 1_000_000}, true); !errors.Is(err, ErrLoading) {
			t.Errorf("unattended %s while loading: %v", operation, err)
		}
	}
	if ErrLoading.Error() != "Cargando la liga, espera a que termine" {
		t.Errorf("the refusal the page shows: %q", ErrLoading.Error())
	}

	loading = false
	if _, err := g.Confirm(summary.Token, true, true); err != nil {
		t.Errorf("the token is still good once the league is loaded: %v", err)
	}
}

// A ceiling that could not be read is unknown, not zero: whatever is judged by it goes through
// with that said, never refused and never warned as unprofitable.
func TestAnUnreadCeilingIsSaidAndNeverBlocks(t *testing.T) {
	unread := Player{Name: "Barato", Available: true, CeilingUnread: true}
	args := Args{MarketID: "m", OfferID: "o", BidID: "b", PlayerTeamID: "slot", Amount: 1}
	for name := range JudgedByCeiling {
		warnings, err := check(name, args, unread, nil, nil)
		joined := strings.Join(warnings, " | ")
		if err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
		if !strings.Contains(joined, "no he podido leer la ficha de futbolfantasy de Barato: sin techo rentable, decide tú") {
			t.Errorf("%s does not say the ceiling is unknown: %s", name, joined)
		}
		if strings.Contains(joined, "rentabilidad") || strings.Contains(joined, "puja maxima rentable") {
			t.Errorf("%s judged an unknown ceiling: %s", name, joined)
		}
	}
	warnings, err := check("sell_to_market", args, unread, nil, nil)
	if err != nil || strings.Contains(strings.Join(warnings, " "), "futbolfantasy") {
		t.Errorf("a listing does not read the ceiling: %v %v", warnings, err)
	}
}

// The stored ceiling standing in for a page that could not be read is judged by, and its age said.
func TestAStoredCeilingSaysHowOldItIs(t *testing.T) {
	who := Player{Name: "Barato", Available: true, MinBid: 1, IdealBid: 5, CeilingAge: "hace 9 h"}
	warnings, err := check("bid", Args{MarketID: "m", Amount: 6}, who, nil, nil)
	joined := strings.Join(warnings, " | ")
	if err != nil || !strings.Contains(joined, "su techo rentable es el guardado hace 9 h") ||
		!strings.Contains(joined, "por encima de la puja maxima rentable") {
		t.Errorf("%v: %s", err, joined)
	}
}

func TestTakingABidOrAnOfferBackDoesNotWaitForTheBalance(t *testing.T) {
	g := guard(t, 50_000_000)
	reads := 0
	g.Cash = func(string) (int64, error) { reads++; return 50_000_000, nil }
	for _, name := range []string{"cancel_offer", "cancel_bid"} {
		if _, err := g.Prepare(name, Args{MarketID: "M", OfferID: "O", BidID: "B"},
			Player{Name: "X"}, true); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if reads != 0 {
		t.Errorf("read the balance %d times for operations that move no money", reads)
	}
	if _, err := g.Prepare("bid", bidArgs(1_000_000), Player{Name: "X", IdealBid: 2_000_000},
		true); err != nil || reads != 1 {
		t.Errorf("a bid is still checked against the balance: %v, %d reads", err, reads)
	}
}

// A clause rise that kept the cached balance showed its cost under the next click instead.
func TestEverySpendRereadsTheBalance(t *testing.T) {
	for name := range Spends {
		if !slices.Contains(config.Closure(Operations[name].Effects...), "money") {
			t.Errorf("%s spends money but keeps the cached balance", name)
		}
		if !slices.Contains(Moves(name), "cash") {
			t.Errorf("%s spends money but cannot be credited with the balance moving", name)
		}
	}
}

func TestMovesOfAnActionThatTouchesNoFigure(t *testing.T) {
	for _, name := range []string{"favourite", "save_lineup", "always"} {
		if moves := Moves(name); len(moves) != 0 {
			t.Errorf("%s moves %v, want nothing", name, moves)
		}
	}
}
