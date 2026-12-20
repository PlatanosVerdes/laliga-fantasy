// Package policies is the standing instructions: keep a player listed, sell him when an
// offer is good enough, pay a clause the moment it opens. A port of fantasy/policies.py.
//
// Nothing here decides on its own what a good price is, and nothing sells a player unless
// you named the number or ticked the box. Two ways to authorise a sale and no third; without
// one of them a good offer produces a notice and you decide.
package policies

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/eleven"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/files"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

type Row = map[string]any

// Policy is one player's standing instructions.
type Policy struct {
	ID          string   `json:"id"`
	Name        string   `json:"name,omitempty"`
	AlwaysList  bool     `json:"always_listed,omitempty"`
	MinPrice    *float64 `json:"min_price,omitempty"`
	AcceptAbove *float64 `json:"accept_above,omitempty"`
	AutoSell    bool     `json:"auto_sell,omitempty"`
	Raid        bool     `json:"raid,omitempty"`
	MaxPay      *float64 `json:"max_pay,omitempty"`
	// Owner is the manager the raid was armed against, and empty means armed before it was
	// recorded, which disarms nothing. See Traded.
	Owner string `json:"owner,omitempty"`
	// Shield buys a 24h shield on one of your own players at ShieldAt. It is one-shot: the
	// cover it buys is worth nothing outside the hours somebody could actually pay his clause,
	// so the instruction is an appointment and not a state to keep.
	Shield   bool    `json:"shield,omitempty"`
	ShieldAt *string `json:"shield_at,omitempty"`
	// ShieldQueue is the shields booked after ShieldAt, soonest first. Each one moves up into
	// ShieldAt when the one before it is bought or goes stale.
	ShieldQueue []string `json:"shield_queue,omitempty"`
	// AutoShield is a standing switch, unlike Shield: see AutoShieldPlan.
	AutoShield bool `json:"auto_shield,omitempty"`
	// RaiseAt and RaiseAmount book one clause raise on a player of yours: see RaisePlan.
	RaiseAt     *string  `json:"raise_at,omitempty"`
	RaiseAmount *float64 `json:"raise_amount,omitempty"`
}

// What counts as a good offer, when you would rather not pick a number: the highest of three
// references, because each catches a different way of being underpaid — your asking price,
// 1.02x market value (the app's own "buen precio" band, above where the daily automatic
// offers top out), and futbolfantasy's maximum profitable bid, since somebody paying more
// than the player can return is the winning side of the trade.
const GoodOverValue = 1.02

// Squad rules: eleven legal starters need a keeper, three defenders and three midfielders.
// Kept for what reads it from outside; what a sale is judged against is eleven.Room.
var MinPerPosition = map[int]int{1: 1, 2: 3, 3: 3, 4: 1}

// ListingGrace is how long past its own expiry a listing is still believed. A second, only so
// that an advert expiring this very instant is not called dead a moment early.
const ListingGrace = time.Second

// LiveListing is the player's listing as it stands right now, and nothing at all once it has
// expired.
//
// The feed keeps returning a listing after its own expiration date, until the game's daily
// rotation clears it, and for those hours the player is simply not on sale however loudly the
// market list says he is. The rule used to live in the serve loop, which meant only the half of
// the code that *acts* could see it: the page read the raw feed and said "ya listado a 5.437.025"
// about a player who was not in the market at all, while the engine was already trying to list
// him again. One rule in one place, so the page and the engine cannot disagree about something
// you can go and check in the app.
//
// A listing with no date is believed: no date is missing information, not an expired advert.
func LiveListing(player Row, now time.Time) Row {
	listing := mapOf(player["market"])
	if listing == nil {
		return nil
	}
	expires := text(listing["expires"])
	if expires == "" {
		return listing
	}
	when, err := time.Parse(time.RFC3339, expires)
	if err != nil || now.Before(when.Add(ListingGrace)) {
		return listing
	}
	return nil
}

// clock is a timestamp the way these reasons are read: the day and the hour, in the server's
// own timezone, which is what somebody compares against the app.
func clock(stamp string) string {
	when, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return when.Local().Format("02/01 15:04")
}

type Store struct {
	profile config.Profile
	// mu makes every read-modify-write of the file one step. The engine, a rebuild and a click
	// all edit it, and two edits that read the same version lost each other's changes.
	mu sync.Mutex
}

var (
	openMu sync.Mutex
	opened = map[string]*Store{}
)

// One store per file, so everyone writing it shares its lock.
func Open(profile config.Profile) *Store {
	openMu.Lock()
	defer openMu.Unlock()
	if store := opened[profile.PolicyFile]; store != nil {
		return store
	}
	store := &Store{profile: profile}
	opened[profile.PolicyFile] = store
	return store
}

func (s *Store) Load() (map[string]Policy, error) {
	body, err := os.ReadFile(s.profile.PolicyFile)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]Policy{}, nil
		}
		return nil, err
	}
	var out map[string]Policy
	// A file that will not parse is an error, never an empty set: the next save would turn it
	// into one and every armed instruction would be gone.
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%s no es un JSON valido: %w", s.profile.PolicyFile, err)
	}
	if out == nil {
		out = map[string]Policy{}
	}
	return out, nil
}

func (s *Store) Save(policies map[string]Policy) error {
	if err := s.profile.EnsureDirs(); err != nil {
		return err
	}
	blob, err := json.MarshalIndent(policies, "", "  ")
	if err != nil {
		return err
	}
	return files.WriteAtomic(s.profile.PolicyFile, blob, 0o600)
}

// Update loads the instructions, lets change edit them and saves them if it says so, all under
// the one lock. Every edit goes through here.
func (s *Store) Update(change func(armed map[string]Policy) (bool, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	armed, err := s.Load()
	if err != nil {
		return err
	}
	changed, err := change(armed)
	if err != nil || !changed {
		return err
	}
	return s.Save(armed)
}

// GoodOfferFloor is (bar, which reference set it). The winning reference is quoted in the
// reason, so the number is never a mystery.
func GoodOfferFloor(player Row, policy Policy) (int64, string) {
	value := number(player["value"])
	listing := mapOf(player["market"])

	type candidate struct {
		amount int64
		source string
	}
	candidates := []candidate{
		{int64(number(listing["min_bid"])), "lo que pides"},
		{0, "un 2% sobre su valor"},
		{int64(number(player["ideal_bid"])), "la puja maxima rentable de futbolfantasy"},
		{0, "tu precio minimo"},
	}
	if value != 0 {
		candidates[1].amount = int64(value * GoodOverValue)
	}
	if policy.MinPrice != nil {
		candidates[3].amount = int64(*policy.MinPrice)
	}

	best := candidates[0]
	for _, item := range candidates[1:] {
		if item.amount > best.amount {
			best = item
		}
	}
	return best.amount, best.source
}

// SquadRoom is how many of that position could be sold with a legal eleven still standing.
// A price can be excellent and the sale still be a mistake.
//
// It used to answer "how many above the floor for his position", which is eight players in
// total and says nothing about fielding eleven: with a squad of exactly eleven it cleared the
// sale of any player in surplus at his position and left ten, which no formation fields.
func SquadRoom(players []Row, positionID int) int {
	counts := map[int]int{}
	for _, player := range players {
		if truthy(player["is_mine"]) {
			counts[int(number(player["position_id"]))]++
		}
	}
	return eleven.Room(counts, positionID)
}

// Plan is what the standing instructions would do right now, without doing it. Returned
// whether or not writes are enabled, because the plan is the useful part even when nothing
// executes.
//
// `now` is a parameter rather than a clock read inside, because whether a player is listed is a
// question about an instant: the listing the feed hands over may already have expired.
func Plan(players []Row, policies map[string]Policy, now time.Time) []Row {
	actions := []Row{}
	// The squad the next sale is judged against, not the one this pass started with. A cycle
	// may perform three operations, and with every sale measured against the same untouched
	// squad two of them could each be "one to spare" and leave ten between them. The raids
	// already spend the balance down this way; this is the same idea for the eleven.
	counts := map[int]int{}
	for _, player := range players {
		if truthy(player["is_mine"]) {
			counts[int(number(player["position_id"]))]++
		}
	}
	for _, player := range players {
		policy, armed := policies[text(player["id"])]
		if !armed || !policy.AlwaysList {
			continue
		}
		if !truthy(player["is_mine"]) {
			actions = append(actions, Row{
				"player_id": text(player["id"]), "name": player["name"],
				"action": "ninguna", "why": "ya no es tuyo"})
			continue
		}

		value := number(player["value"])
		floor := value
		if policy.MinPrice != nil && *policy.MinPrice != 0 {
			floor = *policy.MinPrice
		}
		// The advert as it stands now, not as the last read of the feed remembers it.
		advertised := mapOf(player["market"])
		listing := LiveListing(player, now)
		offers := rowsOf(player["offers"])
		var best Row
		if len(offers) > 0 {
			best = offers[0]
		}
		asking := number(listing["min_bid"])
		if asking == 0 {
			asking = floor
		}
		if asking == 0 {
			asking = value
		}

		// Two ways to authorise a sale, and no third.
		var threshold *int64
		source := "tu limite"
		if policy.AcceptAbove != nil && *policy.AcceptAbove != 0 {
			amount := int64(*policy.AcceptAbove)
			threshold = &amount
		} else if policy.AutoSell {
			amount, why := GoodOfferFloor(player, policy)
			threshold, source = &amount, why
		}

		positionID := int(number(player["position_id"]))
		room := eleven.Room(counts, positionID)
		bestAmount := number(best["money"])
		// What the write guard would refuse is not proposed: an offer with no live listing to
		// answer it against, or a fit player inside the league's hold. Refused every cycle, it
		// held a slot of the cap and the player was never relisted.
		available, known := player["available"].(bool)
		takeable := listing != nil && !(truthy(player["sale_locked"]) && (!known || available))
		if !takeable {
			best = nil
		}

		if threshold != nil && best != nil && bestAmount >= float64(*threshold) && room <= 0 {
			// Good price, bad idea: after this sale there is no eleven to field. Either he is
			// the last one at his position or the squad is down to eleven and every sale is.
			actions = append(actions, Row{
				"player_id": text(player["id"]), "name": player["name"],
				"action": "avisar", "amount": int64(bestAmount),
				"offer_id": text(best["id"]), "market_id": listing["market_id"],
				"why": fmt.Sprintf("ofrecen %s (por encima de %s), pero venderlo te deja sin "+
					"once que alinear: ficha antes y decides tu",
					money(int64(bestAmount)), money(*threshold))})
			continue
		}

		if threshold != nil && best != nil && bestAmount >= float64(*threshold) {
			// He is gone as far as the rest of this plan is concerned.
			counts[positionID]--
			actions = append(actions, Row{
				"player_id": text(player["id"]), "name": player["name"],
				"action": "aceptar_oferta", "amount": int64(bestAmount),
				"offer_id": text(best["id"]), "market_id": listing["market_id"],
				"why": fmt.Sprintf("ofrecen %s, %s es %s", money(int64(bestAmount)), source,
					money(*threshold))})
			continue
		}

		if listing == nil {
			price := int64(math.Max(floor, value))
			why := fmt.Sprintf("no esta en el mercado; lo listo a %s", money(price))
			// An advert that ran out and one that never existed both need listing, but they are
			// not the same news: the feed still reports the expired one, so saying which it is
			// is what stops the page and the app from looking like they disagree.
			if stale := text(advertised["expires"]); stale != "" {
				why = fmt.Sprintf("su anuncio caduco el %s; lo vuelvo a listar a %s",
					clock(stale), money(price))
			}
			actions = append(actions, Row{
				"player_id": text(player["id"]), "name": player["name"],
				// The API lists by squad slot, not by player: without it the call travels with
				// playerId "" and comes back 400.
				"player_team_id": player["player_team_id"],
				"action":         "poner_en_venta", "amount": price, "why": why})
			continue
		}

		listedAt := int64(number(listing["min_bid"]))
		why := fmt.Sprintf("listado a %s", money(listedAt))
		// Until when, because "ya listado" is a claim about the market you cannot check without
		// a date on it, and it is the claim that turned out to be wrong.
		if until := text(listing["expires"]); until != "" {
			why += fmt.Sprintf(" hasta el %s", clock(until))
		}
		if best != nil {
			why += fmt.Sprintf(", mejor oferta %s", money(int64(bestAmount)))
		} else {
			why += ", sin ofertas"
		}
		// An offer that already covers the asking price, on a player nobody authorised
		// selling: worth saying out loud rather than leaving in a table nobody reads. A
		// notice, not an action — Enforce skips it.
		if best != nil && threshold == nil && listedAt != 0 && bestAmount >= float64(listedAt) {
			actions = append(actions, Row{
				"player_id": text(player["id"]), "name": player["name"],
				"action": "avisar", "amount": int64(bestAmount),
				"offer_id": text(best["id"]), "market_id": listing["market_id"],
				"why": fmt.Sprintf("ofrecen %s, lo que pides (%s); no vendo solo, decides tu",
					money(int64(bestAmount)), money(listedAt))})
			continue
		}
		if threshold == nil {
			why += "; no vendo solo"
		}
		actions = append(actions, Row{"player_id": text(player["id"]), "name": player["name"],
			"action": "ninguna", "why": why})
	}
	return actions
}

// RaidPlan is the scheduled clause raids: pay the moment the lock lifts, if it is still worth
// it. A clause is not a fixed price — the owner can raise it or shield the player — so the
// instruction carries max_pay and stands down rather than overpaying for yesterday's price.
//
// Several raids can open at the same instant, and each one spends the same balance: checking
// every clause against the starting cash says yes to all of them and leaves the balance
// negative. So the payable ones go into a queue — best points per million paying the clause
// first — and the balance is spent down along it; whoever no longer fits stands down with the
// reason, and gets his turn on a later cycle if he is still there.
func RaidPlan(players []Row, policies map[string]Policy, cash float64,
	window *schedule.Window) []Row {
	actions := []Row{}
	queue := []Row{}
	for _, player := range players {
		policy, armed := policies[text(player["id"])]
		if !armed || !policy.Raid {
			continue
		}
		clause := number(player["clause"])
		ceiling := int64(0)
		if policy.MaxPay != nil {
			ceiling = int64(*policy.MaxPay)
		}
		row := Row{"player_id": text(player["id"]), "name": player["name"],
			"clause": clause, "max_pay": ceiling, "owner": player["owner"],
			"owner_team_id": player["owner_team_id"]}

		switch {
		// Already yours: the instruction is spent, whether the raid paid it or you signed
		// him another way. Leaving the row turned the section into a list of players you
		// were not going to clause, which is the opposite of what it is for.
		case truthy(player["is_mine"]):
			continue
		// No cap, no automatic payment. The page always demands an amount when arming a raid, but
		// a policies.json edited by hand does not, and "pay whatever it costs" is not something
		// anybody authorised: without this the ceiling of zero skipped its own check and the only
		// remaining limit was the balance.
		case ceiling == 0:
			actions = append(actions, merge(row, Row{"action": "sin_limite",
				"why": "no tiene pago maximo: no pago solo sin un limite escrito"}))
		case text(player["owner"]) == "":
			actions = append(actions, merge(row, Row{"action": "ninguna",
				"why": "ya no lo tiene nadie"}))
		case truthy(player["shielded"]):
			actions = append(actions, merge(row, Row{"action": "bloqueada",
				"why": fmt.Sprintf("%s lo ha blindado", text(player["owner"]))}))
		// Two things hold a raid and they hold it at once: the window, which is the whole
		// league's, and the player's own 14-day lock. The one worth naming is the one that ends
		// last, because the other promises an hour at which nothing is going to happen — Agoumé
		// read "reabre el domingo a las 21:00" while his clause was locked until the Tuesday.
		case truthy(player["clause_locked"]) || (window != nil && !window.Open):
			actions = append(actions, merge(row, Row{"action": "esperando",
				"why": holdingUp(player, window)}))
		case ceiling != 0 && clause > float64(ceiling):
			actions = append(actions, merge(row, Row{"action": "cancelada",
				"why": fmt.Sprintf("la clausula subio a %s, tu limite es %s",
					money(int64(clause)), money(ceiling))}))
		default:
			queue = append(queue, merge(row, Row{"amount": int64(clause),
				"player_team_id": player["player_team_id"],
				"ppm_at_clause":  pointsPerMillion(player, clause)}))
		}
	}
	return append(actions, spendDown(queue, cash)...)
}

// shortWhen is a stamp inside a sentence: "el lun 07/09 a las 21:30", and nothing at all for
// anything unparseable, so a reason never carries half a date.
// holdingUp says what a raid is actually waiting for. Both reasons can be live at once, and the
// one that binds is whichever ends later: the clause lock is in hours off the player's own row,
// the window is an instant off the calendar.
func holdingUp(player Row, window *schedule.Window) string {
	locked, hours := truthy(player["clause_locked"]), number(player["clause_hours_left"])
	shut := window != nil && !window.Open

	clauseWhy := "clausula bloqueada"
	if hours != 0 {
		clauseWhy += fmt.Sprintf(", se abre en %.0fh", hours)
	}
	windowWhy := "la ventana de clausulas esta cerrada, la jornada esta a punto de empezar"
	if shut && window.OpensAt != "" {
		windowWhy += ", reabre " + shortWhen(window.OpensAt)
	}

	switch {
	case locked && shut:
		// Without an hour on one of the two there is nothing to compare, so the player's own
		// lock wins: it is the one that outlasts a matchday's build-up nearly every time.
		opens, ok := parseWhen(window.OpensAt)
		if hours == 0 || !ok {
			return clauseWhy
		}
		if time.Until(opens).Hours() > hours {
			return windowWhy
		}
		return clauseWhy
	case locked:
		return clauseWhy
	default:
		return windowWhy
	}
}

func parseWhen(stamp string) (time.Time, bool) {
	when, err := time.Parse(time.RFC3339, stamp)
	return when, err == nil
}

func shortWhen(stamp string) string {
	when, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	when = when.Local()
	days := []string{"dom", "lun", "mar", "mie", "jue", "vie", "sab"}
	return fmt.Sprintf("el %s %02d/%02d a las %02d:%02d", days[int(when.Weekday())],
		when.Day(), int(when.Month()), when.Hour(), when.Minute())
}

// ShieldGrace is how long after its hour a scheduled shield may still be bought. A cycle can be
// missed — a rebuild running long, the Pi rebooting — and buying it an hour late still covers
// most of what it was meant to cover. Days late it would cover the wrong day entirely, and the
// instruction is better dropped than fired blind.
const ShieldGrace = 2 * time.Hour

// ShieldPlan is the scheduled shields: buy 24h of cover on your own player at the hour you
// picked. It only ever acts on your own players and it never spends money — the shield costs an
// advert the API takes on trust — so what it has to get right is the hour and the once.
//
// Waiting is the normal state here, and the reason says which hour it is waiting for: a shield
// spent while nobody can pay a clause anyway buys nothing.
// RoundFull says whether the matchday a shield bought at that instant counts against has
// already spent its shields, and which matchday that is.
type RoundFull func(at time.Time) (week int, full bool)

func ShieldPlan(players []Row, policies map[string]Policy, now time.Time, full RoundFull) []Row {
	actions := []Row{}
	for _, player := range players {
		policy, armed := policies[text(player["id"])]
		if !armed || !policy.Shield {
			continue
		}
		row := Row{"player_id": text(player["id"]), "name": player["name"],
			"player_team_id": player["player_team_id"], "shield_at": policy.ShieldAt}

		when, hasHour := parseStamp(policy.ShieldAt)
		week, spent := 0, false
		if full != nil {
			week, spent = full(now)
		}
		switch {
		case !truthy(player["is_mine"]):
			actions = append(actions, merge(row, Row{"action": "ninguna",
				"why": "ya no es tuyo, no hay nada que blindar"}))
		case truthy(player["shielded"]):
			why := "ya esta blindado"
			if until := shortWhen(text(player["shielded_until"])); until != "" {
				why += ", acaba " + until
			}
			actions = append(actions, merge(row, Row{"action": "ninguna", "why": why}))
		case spent && (!hasHour || !now.Before(when)):
			actions = append(actions, merge(row, Row{"action": "sin_cupo",
				"why": fmt.Sprintf("la jornada %d ya tiene sus dos blindajes", week)}))
		case !hasHour:
			actions = append(actions, merge(row, Row{"action": "blindar",
				"why": "sin hora: lo blindo en cuanto lo veo"}))
		case now.Before(when):
			actions = append(actions, merge(row, Row{"action": "esperando",
				"why": "lo blindo " + shortWhen(*policy.ShieldAt)}))
		case now.Sub(when) > ShieldGrace:
			actions = append(actions, merge(row, Row{"action": "cancelada",
				"why": fmt.Sprintf("su hora era %s y ya pasaron mas de %.0fh",
					shortWhen(*policy.ShieldAt), ShieldGrace.Hours())}))
		default:
			actions = append(actions, merge(row, Row{"action": "blindar",
				"why": "le tocaba " + shortWhen(*policy.ShieldAt)}))
		}
	}
	return actions
}

// parseStamp reads one of the API's dates, and says so when there is nothing to read.
func parseStamp(value *string) (time.Time, bool) {
	if value == nil || *value == "" {
		return time.Time{}, false
	}
	when, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		return time.Time{}, false
	}
	return when, true
}

// pointsPerMillion is what the clause buys: expected points per million paid. Zero when there
// is nothing to divide, which sends the player to the back of the queue rather than the front.
func pointsPerMillion(player Row, clause float64) float64 {
	if clause <= 0 {
		return 0
	}
	return number(player["xpts"]) / (clause / 1e6)
}

// spendDown turns the payable raids into an ordered queue and pays along it while the balance
// lasts. Order is points per million first and the cheaper clause second: with two raids of the
// same worth, paying the cheap one leaves room for the next.
func spendDown(queue []Row, cash float64) []Row {
	sort.SliceStable(queue, func(one, two int) bool {
		left, right := number(queue[one]["ppm_at_clause"]), number(queue[two]["ppm_at_clause"])
		if left != right {
			return left > right
		}
		return number(queue[one]["clause"]) < number(queue[two]["clause"])
	})
	return spendAlong(queue, cash, "pagar_clausula", func(row Row, left float64) string {
		return fmt.Sprintf("abierta a %s, por debajo de tu limite de %s; rinde %.2f pts "+
			"por millon y quedarian %s", money(int64(number(row["amount"]))),
			money(int64(number(row["max_pay"]))), number(row["ppm_at_clause"]), money(int64(left)))
	})
}

// spendAlong pays an ordered queue while the balance lasts: whoever no longer fits stands down
// with what is ahead of him, and the balance never goes below zero.
func spendAlong(queue []Row, cash float64, ready string, why func(row Row, left float64) string) []Row {
	remaining := cash
	var ahead []string
	out := make([]Row, 0, len(queue))
	for _, row := range queue {
		cost := number(row["amount"])
		if cost > remaining {
			short := fmt.Sprintf("cuesta %s y te quedan %s", money(int64(cost)),
				money(int64(remaining)))
			if len(ahead) > 0 {
				short += ": antes va " + strings.Join(ahead, ", ")
			}
			out = append(out, merge(row, Row{"action": "sin_saldo", "why": short}))
			continue
		}
		remaining -= cost
		out = append(out, merge(row, Row{"action": ready, "queue_position": len(ahead) + 1,
			"why": why(row, remaining)}))
		ahead = append(ahead, text(row["name"]))
	}
	return out
}

// money is the page's thousands-with-dots format, which these reasons are read in.
func money(amount int64) string {
	text := strconv.FormatInt(amount, 10)
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	var groups []string
	for len(text) > 3 {
		groups = append([]string{text[len(text)-3:]}, groups...)
		text = text[:len(text)-3]
	}
	groups = append([]string{text}, groups...)
	out := strings.Join(groups, ".")
	if negative {
		return "-" + out
	}
	return out
}

// SortedIDs keeps output stable for comparison.
func SortedIDs(policies map[string]Policy) []string {
	ids := make([]string, 0, len(policies))
	for id := range policies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func merge(base, extra Row) Row {
	out := make(Row, len(base)+len(extra))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range extra {
		out[key] = value
	}
	return out
}

func rowsOf(value any) []Row {
	switch typed := value.(type) {
	case []Row:
		return typed
	case []any:
		out := make([]Row, 0, len(typed))
		for _, item := range typed {
			if row, ok := item.(Row); ok {
				out = append(out, row)
			}
		}
		return out
	}
	return nil
}

func mapOf(value any) Row {
	if row, ok := value.(Row); ok {
		return row
	}
	return nil
}

func text(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case *string:
		if typed == nil {
			return ""
		}
		return *typed
	case float64:
		if typed == math.Trunc(typed) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return ""
}

func number(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case *float64:
		if typed == nil {
			return 0
		}
		return *typed
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0
		}
		return parsed
	}
	return 0
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case *bool:
		return typed != nil && *typed
	case *float64:
		return typed != nil && *typed != 0
	case float64:
		return typed != 0
	case string:
		return typed != ""
	}
	return false
}

// Set writes one instruction, merging with whatever is already stored so a page that only
// knows about one switch cannot wipe the amounts. Keys listed in unset are cleared.
func (s *Store) Set(id string, apply func(*Policy), unset ...string) (Policy, error) {
	var entry Policy
	err := s.Update(func(armed map[string]Policy) (bool, error) {
		entry = set(armed, id, apply, unset...)
		return true, nil
	})
	return entry, err
}

func set(armed map[string]Policy, id string, apply func(*Policy), unset ...string) Policy {
	entry := armed[id]
	entry.ID = id
	apply(&entry)
	for _, key := range unset {
		switch key {
		case "min_price":
			entry.MinPrice = nil
		case "accept_above":
			entry.AcceptAbove = nil
		case "max_pay":
			entry.MaxPay = nil
		case "shield_at":
			entry.ShieldAt = nil
		}
	}
	armed[id] = entry
	return entry
}

// Clear takes one instruction off a player and leaves the rest alone: somebody can have a
// player always-listed and shield-armed, and calling off one is not calling off the other. With
// nothing left the entry goes, so the file does not fill up with instructions that say nothing.
func (s *Store) Clear(id, what string) error {
	return s.Update(func(armed map[string]Policy) (bool, error) { return clearOne(armed, id, what) })
}

func clearOne(armed map[string]Policy, id, what string) (bool, error) {
	entry, exists := armed[id]
	if !exists {
		return false, nil
	}
	switch what {
	case "raid":
		entry.Raid, entry.MaxPay = false, nil
	case "shield":
		entry.Shield, entry.ShieldAt, entry.ShieldQueue = false, nil, nil
	case "auto_shield":
		entry.AutoShield = false
	case "raise":
		entry.RaiseAt, entry.RaiseAmount = nil, nil
	case "listing":
		entry.AlwaysList, entry.AutoSell = false, false
		entry.MinPrice, entry.AcceptAbove = nil, nil
	default:
		return false, fmt.Errorf("no se que instruccion es %q", what)
	}
	if entry.silent() {
		delete(armed, id)
	} else {
		armed[id] = entry
	}
	return true, nil
}

// silent is an entry that no longer asks for anything.
func (p Policy) silent() bool {
	return !p.AlwaysList && p.MinPrice == nil && p.AcceptAbove == nil && !p.AutoSell &&
		!p.Raid && p.MaxPay == nil && !p.Shield && p.ShieldAt == nil && len(p.ShieldQueue) == 0 &&
		!p.AutoShield && p.RaiseAt == nil && p.RaiseAmount == nil
}

// ShieldTimes is every shield booked on the player, soonest first.
func (p Policy) ShieldTimes() []string {
	if !p.Shield || p.ShieldAt == nil {
		return nil
	}
	return append([]string{*p.ShieldAt}, p.ShieldQueue...)
}

// BookShield adds one hour to the player's shields, keeping them in order and without repeats.
func (s *Store) BookShield(id, name, at string) (Policy, error) {
	return s.Set(id, func(policy *Policy) {
		policy.Name = name
		times := policy.ShieldTimes()
		for _, booked := range times {
			if booked == at {
				return
			}
		}
		times = append(times, at)
		sort.Slice(times, func(i, j int) bool { return stampBefore(times[i], times[j]) })
		policy.Shield = true
		policy.ShieldAt, policy.ShieldQueue = &times[0], times[1:]
	})
}

// UnbookShield drops one booked hour, and the whole instruction with the last one.
func (s *Store) UnbookShield(id, at string) error {
	return s.Update(func(armed map[string]Policy) (bool, error) { return unbook(armed, id, at) })
}

func unbook(armed map[string]Policy, id, at string) (bool, error) {
	kept := []string{}
	for _, booked := range armed[id].ShieldTimes() {
		if booked != at {
			kept = append(kept, booked)
		}
	}
	if len(kept) == 0 {
		return clearOne(armed, id, "shield")
	}
	set(armed, id, func(policy *Policy) {
		policy.ShieldAt, policy.ShieldQueue = &kept[0], kept[1:]
	})
	return true, nil
}

// AdvanceShield moves the next booked shield up once the current one is bought or stale.
func (s *Store) AdvanceShield(id string) error {
	return s.Update(func(armed map[string]Policy) (bool, error) {
		times := armed[id].ShieldTimes()
		if len(times) <= 1 {
			return clearOne(armed, id, "shield")
		}
		return unbook(armed, id, times[0])
	})
}

func stampBefore(one, two string) bool {
	first, errOne := time.Parse(time.RFC3339, one)
	second, errTwo := time.Parse(time.RFC3339, two)
	if errOne != nil || errTwo != nil {
		return one < two
	}
	return first.Before(second)
}

func (s *Store) Remove(id string) error {
	return s.Update(func(armed map[string]Policy) (bool, error) {
		_, found := armed[id]
		delete(armed, id)
		return found, nil
	})
}

// Sold is the ids whose sell-side instructions or booked raise can never run again: the player is
// in the universe and is not yours any more. An id the universe says nothing about is left alone:
// a missing player is a world that came back short, not a sale.
//
// A raid is not sell-side: it aims at somebody else's player, so not being yours is its
// normal state.
func Sold(mine map[string]bool, policies map[string]Policy) []string {
	var stale []string
	for _, id := range SortedIDs(policies) {
		policy := policies[id]
		if !policy.AlwaysList && !policy.AutoSell && policy.RaiseAt == nil &&
			policy.MinPrice == nil && policy.AcceptAbove == nil {
			continue
		}
		if owned, known := mine[id]; !known || owned {
			continue
		}
		stale = append(stale, id)
	}
	return stale
}

// Signed is the ids whose scheduled raid can never run again: the player is in the universe
// and is already yours. Same guard as Sold — an id the universe says nothing about is left
// alone, because a missing player is a short read, not a signing.
func Signed(mine map[string]bool, policies map[string]Policy) []string {
	var done []string
	for _, id := range SortedIDs(policies) {
		if !policies[id].Raid {
			continue
		}
		if owned, known := mine[id]; !known || !owned {
			continue
		}
		done = append(done, id)
	}
	return done
}

// Traded is the ids whose scheduled raid has lost its target. A clause belongs to a squad slot,
// so a sale hands the player a fresh one at the buyer's price, locked for a fortnight: the raid
// is not waiting for anything, it is pointing at a world that is gone.
//
// A player the universe says nothing about is left alone: that is a short read, the same guard
// Sold and Signed use. Nobody owning him at all counts as lost even when the instruction never
// recorded an owner — there is no clause to pay on a player who belongs to no one, so the order
// is not waiting for anything either.
func Traded(owners map[string]string, known map[string]bool, policies map[string]Policy) []string {
	var stale []string
	for _, id := range SortedIDs(policies) {
		policy := policies[id]
		// Presence, not the value: the caller passes is-mine, which is false for every target.
		if _, seen := known[id]; !policy.Raid || !seen {
			continue
		}
		if owners[id] == "" {
			stale = append(stale, id)
			continue
		}
		if policy.Owner == "" || owners[id] == policy.Owner {
			continue
		}
		stale = append(stale, id)
	}
	return stale
}

// Disarm drops the raid side of these instructions and reports the names it dropped. The sell
// side survives, because a player you now own is exactly who those instructions are about.
//
// Not only tidying: an armed raid left on a player of yours would come back to life the day you
// sell him and pay a clause nobody armed again.
func (s *Store) Disarm(ids ...string) ([]Dropped, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var gone []Dropped
	err := s.Update(func(armed map[string]Policy) (bool, error) {
		gone = disarm(armed, ids)
		return len(gone) > 0, nil
	})
	if err != nil {
		return nil, err
	}
	return gone, nil
}

func disarm(armed map[string]Policy, ids []string) []Dropped {
	var gone []Dropped
	for _, id := range ids {
		entry, found := armed[id]
		if !found || !entry.Raid {
			continue
		}
		name := entry.Name
		if name == "" {
			name = id
		}
		gone = append(gone, Dropped{ID: id, Name: name, Amount: entry.MaxPay})
		entry.Raid, entry.MaxPay = false, nil
		if entry.silent() {
			delete(armed, id)
			continue
		}
		armed[id] = entry
	}
	return gone
}

// Dropped is an instruction that was taken down, carrying enough to write it into a log: an id
// alone is not a name, and a name alone is not a link to the player.
type Dropped struct {
	ID     string
	Name   string
	Amount *float64
}

// Forget drops the sell side and the booked raise of these instructions and reports the names it
// dropped. A scheduled raid on the same player survives, because that one is still about to happen.
func (s *Store) Forget(ids ...string) ([]Dropped, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var gone []Dropped
	err := s.Update(func(armed map[string]Policy) (bool, error) {
		gone = forget(armed, ids)
		return len(gone) > 0, nil
	})
	if err != nil {
		return nil, err
	}
	return gone, nil
}

func forget(armed map[string]Policy, ids []string) []Dropped {
	var gone []Dropped
	for _, id := range ids {
		entry, found := armed[id]
		if !found {
			continue
		}
		name := entry.Name
		if name == "" {
			name = id
		}
		gone = append(gone, Dropped{ID: id, Name: name})
		if !entry.Raid {
			delete(armed, id)
			continue
		}
		entry.AlwaysList, entry.AutoSell = false, false
		entry.MinPrice, entry.AcceptAbove = nil, nil
		entry.RaiseAt, entry.RaiseAmount = nil, nil
		armed[id] = entry
	}
	return gone
}
