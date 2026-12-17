// Package state is the rendered world plus a version that only moves when something
// changed. Serving is decoupled from refreshing: a failed refresh keeps the last good
// answer up and surfaces in /healthz instead of taking the page down with it.
package state

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/httpx"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/outcomes"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

// Builder produces the world. Injected so the state can be exercised without a network.
type Builder func() (*model.Universe, error)

// Snapshot is the handful of figures an operation moves, for a before/after comparison.
// Read from the payload already in memory, so taking one costs nothing.
type Snapshot struct {
	Cash       float64 `json:"cash"`
	Squad      int     `json:"squad"`
	SquadValue float64 `json:"squad_value"`
	Listed     int     `json:"listed"`
	Offers     int     `json:"offers"`
	Points     float64 `json:"points"`
	Absences   int     `json:"absences"`
}

// Change is one figure that moved, with both ends of it: a panel that only shows the new
// number is a panel that cannot be judged.
type Change struct {
	Before any     `json:"before"`
	After  any     `json:"after"`
	Delta  float64 `json:"delta"`
}

// Effect is what a rebuild moved, and what caused it.
type Effect struct {
	Operation string            `json:"operation"`
	At        string            `json:"at"`
	Changed   map[string]Change `json:"changed"`
}

// Discrete are the figures that only move when something actually happened. Squad value
// drifts on its own every time the market revalues a player, so it is worth reporting
// after an operation but would cry wolf on an ordinary refresh.
var Discrete = []string{"cash", "squad", "listed", "offers", "points", "absences"}

type State struct {
	builder Builder
	// profile is read on every use: a fresh install picks its league after the world is made.
	profile func() config.Profile
	// warm re-renders the page before anybody is told there is something new. A patch or a
	// rebuild invalidates the page cache, and rendering it costs about four seconds on the Pi:
	// paying that in the browser is what made a write feel slow.
	warm func()

	mu sync.RWMutex
	// rebuilding lets one rebuild run at a time. Side by side, each compared the world against
	// the same "before" and announced the same change, and a slow one could land last with older
	// data than a quick one.
	rebuilding sync.Mutex
	universe   *model.Universe
	version    int
	// revision moves on every rebuild and every in-place patch, unlike version, which only
	// moves when the world actually looks different. It is what the page cache keys on: a
	// rebuild that changed nothing still has to produce the same page, and a patch that
	// changed one offer has to produce a different one.
	revision uint64
	// Which league moves have already been written to the log, so a rebuild does not repeat
	// them. Nil until the first pass, which only learns.
	seenMoves map[string]bool
	// What I had pending on the previous pass, to be able to tell how each one ended. Nil until
	// the first pass, which only learns.
	minePending map[string]outcomes.Pending
	// Bids and offers I cancelled, by market id. The market keeps listing them for a minute or
	// two after the DELETE answers, and a rebuild in that window brought them back.
	withdrawn map[string]withdrawal
	// Offers for my players that I accepted or declined, by offer id, for the same reason.
	answered    map[string]time.Time
	generatedAt time.Time
	lastFull    time.Time
	lastError   string
	runs        int
	fingerprint string
	lastEffect  *Effect
	// preview is what a cold start has read so far, shown until the first page is drawn. Kept
	// apart from universe on purpose: every write path and the instructions read universe, and
	// none of them may act on half a league.
	preview *model.Preview

	subs   map[chan []byte]bool
	nudged func(string)
}

func New(profile func() config.Profile, builder Builder) *State {
	return &State{builder: builder, profile: profile, subs: map[chan []byte]bool{}}
}

// OnFirstWatcher is called when a browser connects and nobody was watching. The engine
// uses it to tighten the cadence immediately rather than at the end of a wait planned for
// an empty room.
func (s *State) OnFirstWatcher(hook func(string)) {
	s.mu.Lock()
	s.nudged = hook
	s.mu.Unlock()
}

func (s *State) Universe() *model.Universe {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.universe
}

// Loading is whether the first build is still on its way. Nothing may act until it is over:
// a squad missing reads as players nobody owns, and a market missing as nothing to bid on.
func (s *State) Loading() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.universe == nil
}

// ShowPreview publishes a stage of the cold start for the page that waits on it. Ignored once
// the world is built: a late preview must not stand in for it.
func (s *State) ShowPreview(preview model.Preview) {
	s.mu.Lock()
	if s.universe != nil {
		s.mu.Unlock()
		return
	}
	s.preview = &preview
	s.mu.Unlock()
	slog.Info("preview published", "stage", preview.Stage, "mine", len(preview.Mine.Players),
		"market", len(preview.Market), "rivals", len(preview.Rivals))
	s.publish(map[string]any{"type": "preview", "stage": preview.Stage})
}

// Preview is the cold start's preview, at PreviewComplete once the world is built, or nil when
// this start never published one.
func (s *State) Preview() *model.Preview {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.preview == nil {
		return nil
	}
	preview := *s.preview
	if s.universe != nil {
		preview.Stage = model.PreviewComplete
	}
	return &preview
}

// Payload is the JSON the page and the API read. Keys match the Python server's so the
// same browser code works against either.
func (s *State) Payload() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.universe == nil {
		return map[string]any{}
	}
	return map[string]any{
		"generated_at": s.generatedAt.UTC().Format(time.RFC3339Nano),
		"week":         s.universe.Week,
		"fixtures":     s.universe.Fixtures,
		"market":       s.universe.Market,
		"activity":     s.universe.Activity,
		"cash_model":   s.universe.CashModel,
		"league_teams": s.universe.LeagueTeams,
		"players":      s.universe.Players,
		"my_team_id":   s.universe.MyTeamID,
		"version":      s.version,
	}
}

// ClauseWindow is whether a clause can be paid at all right now. It reads the whole schedule
// and not only this matchday, because when the window opens again is the next matchday's
// business.
func (s *State) ClauseWindow(now time.Time) schedule.Window {
	s.mu.RLock()
	universe := s.universe
	s.mu.RUnlock()
	if universe == nil {
		return schedule.Window{Open: true}
	}
	fixtures := make([]schedule.Fixture, 0, len(universe.Schedule))
	for _, fixture := range universe.Schedule {
		fixtures = append(fixtures, schedule.Fixture{Week: fixture.Week, Kickoff: fixture.Kickoff})
	}
	return schedule.Clauses(fixtures, now)
}

// ShieldUse is one shield already bought, as the league log recorded it.
type ShieldUse struct {
	Player string    `json:"player"`
	At     time.Time `json:"at"`
}

// ShieldQuota is the matchday a shield bought at that instant counts against, and the shields
// of ours already in it. False when there is no world or no calendar to tell.
func (s *State) ShieldQuota(at time.Time) (schedule.Round, []ShieldUse, bool) {
	s.mu.RLock()
	universe := s.universe
	s.mu.RUnlock()
	if universe == nil || universe.MyTeamID == nil {
		return schedule.Round{}, nil, false
	}
	fixtures := make([]schedule.Fixture, 0, len(universe.Schedule))
	for _, fixture := range universe.Schedule {
		fixtures = append(fixtures, schedule.Fixture{Week: fixture.Week, Kickoff: fixture.Kickoff})
	}
	round, ok := schedule.ShieldRound(fixtures, at)
	if !ok {
		return schedule.Round{}, nil, false
	}
	me := ""
	if team := universe.LeagueTeams[*universe.MyTeamID]; team != nil {
		me = team.UserID
	}
	used := []ShieldUse{}
	for _, event := range universe.Activity {
		if event.TypeID != model.ShieldType || event.User1 != me || me == "" {
			continue
		}
		stamp, _ := event.Raw["createdAt"].(string)
		when, err := time.Parse(time.RFC3339, stamp)
		if err != nil || !round.Contains(when) {
			continue
		}
		name := ""
		if event.Player != nil {
			name = *event.Player
		}
		used = append(used, ShieldUse{Player: name, At: when})
	}
	return round, used, true
}

// RivalCash is each rival's estimated cash, by team.
func (s *State) RivalCash() map[string]float64 {
	s.mu.RLock()
	universe := s.universe
	s.mu.RUnlock()
	out := map[string]float64{}
	if universe == nil {
		return out
	}
	for id, team := range universe.LeagueTeams {
		if team != nil && (universe.MyTeamID == nil || id != *universe.MyTeamID) {
			out[id] = team.EstimatedCash
		}
	}
	return out
}

// ShieldRoom is what an automatic shield bought now would be judged against.
func (s *State) ShieldRoom(now time.Time) policies.ShieldRoom {
	room := policies.ShieldRoom{Window: s.ClauseWindow(now)}
	round, used, ok := s.ShieldQuota(now)
	room.Known, room.Round, room.Used = ok, round, len(used)
	for _, cash := range s.RivalCash() {
		room.Richest = max(room.Richest, cash)
	}
	return room
}

// SchedulePayload is the narrow view the scheduler reads.
func (s *State) SchedulePayload() schedule.Payload {
	s.mu.RLock()
	universe := s.universe
	s.mu.RUnlock()
	if universe == nil {
		return schedule.Payload{}
	}

	payload := schedule.Payload{
		Week: schedule.Week{WeekNumber: universe.Week.WeekNumber,
			ClosingWeekDate: universe.Week.ClosingWeekDate},
	}
	for _, listing := range universe.Market {
		payload.Market = append(payload.Market,
			schedule.Listing{PlayerID: listing.PlayerID, Expires: listing.Expires})
	}
	for _, fixture := range universe.Fixtures {
		payload.Fixtures = append(payload.Fixtures, schedule.Fixture{
			Kickoff: fixture.Kickoff, State: fixture.State, LocalID: fixture.LocalID,
			VisitorID: fixture.VisitorID, Local: fixture.Local, Visitor: fixture.Visitor})
	}
	// The armed instructions, because a clause unlock is only a deadline for a player somebody
	// is waiting for. Without this the payload arrived with no policies, the unlock never became
	// a deadline, and the engine slept through the one instant a clause raid can be won.
	if armed, err := policies.Open(s.profile()).Load(); err == nil {
		payload.Policies = make(map[string]schedule.Policy, len(armed))
		for id, policy := range armed {
			entry := schedule.Policy{Raid: policy.Raid, AutoShield: policy.AutoShield,
				RaiseAt: policy.RaiseAt}
			if policy.Shield {
				entry.ShieldAt = policy.ShieldAt
			}
			if policy.AutoShield && payload.ClauseOpens == "" {
				payload.ClauseOpens = s.ClauseWindow(time.Now()).OpensAt
			}
			payload.Policies[id] = entry
		}
	} else {
		slog.Warn("policies unreadable for the scheduler", "reason", err.Error())
	}

	for _, player := range universe.Players {
		row := schedule.Player{ID: player.ID, Name: player.Name, TeamID: player.TeamID,
			IsMine: player.IsMine, ClauseUntil: player.ClauseUntil, ShieldUntil: player.ShieldUntil}
		for _, offer := range player.Offers {
			expires, _ := offer["expirationDate"].(string)
			if expires != "" {
				value := expires
				row.Offers = append(row.Offers, schedule.Offer{ExpirationDate: &value})
			}
		}
		payload.Players = append(payload.Players, row)
	}
	return payload
}

func (s *State) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	shot := Snapshot{}
	if s.universe == nil {
		return shot
	}
	for _, team := range s.universe.LeagueTeams {
		if s.universe.MyTeamID != nil && team.TeamID == *s.universe.MyTeamID {
			shot.Cash = team.EstimatedCash
		}
	}
	for _, player := range s.universe.Players {
		if !player.IsMine {
			continue
		}
		shot.Squad++
		shot.SquadValue += player.Value
		shot.Offers += len(player.Offers)
		shot.Points += player.SeasonPoints
		if player.Absence != nil {
			shot.Absences++
		}
	}
	for _, listing := range s.universe.Market {
		if listing.IsMine {
			shot.Listed++
		}
	}
	return shot
}

// Difference is only what actually moved, so an empty result means the rebuild changed
// nothing worth telling anybody about.
func Difference(before, after Snapshot, keys []string) map[string]Change {
	pick := func(shot Snapshot, key string) float64 {
		switch key {
		case "cash":
			return shot.Cash
		case "squad":
			return float64(shot.Squad)
		case "squad_value":
			return shot.SquadValue
		case "listed":
			return float64(shot.Listed)
		case "offers":
			return float64(shot.Offers)
		case "points":
			return shot.Points
		case "absences":
			return float64(shot.Absences)
		}
		return 0
	}
	changed := map[string]Change{}
	for _, key := range keys {
		left, right := pick(before, key), pick(after, key)
		if left != right {
			changed[key] = Change{Before: left, After: right, Delta: right - left}
		}
	}
	return changed
}

// fingerprint is what counts as a change worth telling the browser about. Who owns whom, on
// what clause, and every manager's cash are in it: a sale between two rivals moves neither the
// market nor the player count, and the page still has to show the new owner and both balances.
func fingerprint(universe *model.Universe) string {
	if universe == nil {
		return ""
	}
	rows := make([]string, 0, len(universe.Market))
	for _, listing := range universe.Market {
		rows = append(rows, listing.MarketID)
	}
	owned := make([]string, 0, len(universe.Players))
	for _, player := range universe.Players {
		if player.OwnerTeamID == nil {
			continue
		}
		clause := 0.0
		if player.Clause != nil {
			clause = *player.Clause
		}
		owned = append(owned, fmt.Sprintf("%s:%s:%.0f:%t:%t", player.ID, *player.OwnerTeamID,
			clause, player.ClauseLocked, player.Shielded))
	}
	slices.Sort(owned)
	cash := make([]string, 0, len(universe.LeagueTeams))
	for _, team := range universe.LeagueTeams {
		cash = append(cash, fmt.Sprintf("%s:%.0f", team.TeamID, team.EstimatedCash))
	}
	slices.Sort(cash)
	blob, _ := json.Marshal(map[string]any{
		"market": rows, "players": len(universe.Players),
		"week": universe.Week.WeekNumber, "owned": owned, "cash": cash,
		"activity": len(universe.Activity),
	})
	sum := sha1.Sum(blob)
	return hex.EncodeToString(sum[:])
}

// Refresh rebuilds and, when something changed, tells every connected browser.
func (s *State) Refresh(cause string) error {
	return s.RefreshWith(cause, false)
}

// RefreshWith can force the version to move even when the world came back identical.
// /refresh is a person pressing a button and expecting the page to react: staying silent
// because the fingerprint matched would look like the button is broken.
func (s *State) RefreshWith(cause string, force bool) error {
	return s.rebuild(cause, force, nil, false)
}

// Settle is the forced rebuild after a person's action. Only the figures in moves go under the
// action's name; the rest moved elsewhere, often an earlier write a stale cache hid until now.
func (s *State) Settle(cause string, moves []string) error {
	return s.rebuild(cause, true, moves, true)
}

func (s *State) rebuild(cause string, force bool, moves []string, bounded bool) error {
	s.rebuilding.Lock()
	defer s.rebuilding.Unlock()
	started := time.Now()
	before := s.Snapshot()
	cashBefore := s.teamCash()
	universe, err := s.builder()
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.mu.Unlock()
		slog.Error("refresh failed", "cause", cause, "reason", err.Error(),
			"ms", time.Since(started).Milliseconds())
		return err
	}

	s.hideWithdrawn(universe, time.Now())
	print := fingerprint(universe)
	s.mu.Lock()
	s.revision++
	changed := force || print != s.fingerprint
	s.universe = universe
	s.generatedAt = time.Now()
	s.lastFull = s.generatedAt
	s.lastError = ""
	s.runs++
	if changed {
		s.fingerprint = print
		s.version++
	}
	version := s.version
	s.mu.Unlock()

	fresh := s.logMoves(universe)
	s.trackMine(universe)
	s.forgetSold(universe)

	// One line per rebuild with what the world now holds: the shape of this line over a day
	// is the only way to tell "quiet league" from "the scrape is silently failing".
	slog.Info("world rebuilt", "cause", cause, "version", version, "changed", changed,
		"ms", time.Since(started).Milliseconds(),
		"players", len(universe.Players), "market", len(universe.Market),
		"matched", universe.MatchedCount, "activity", len(universe.Activity))

	after := s.Snapshot()
	diff := Difference(before, after, Discrete)
	elsewhere := map[string]Change{}
	if bounded {
		for key, change := range diff {
			if !slices.Contains(moves, key) {
				elsewhere[key] = change
				delete(diff, key)
			}
		}
	}
	s.report(cause, version, diff)
	s.report(Unattributed, version, elsewhere)
	s.reportLeague(version, fresh, cashBefore)

	if changed {
		s.announce(map[string]any{"type": "state", "version": version,
			"generated_at": s.generatedAt.UTC().Format(time.RFC3339)})
	}
	return nil
}

// Unattributed is the operation a change is reported under when no action it followed explains it.
const Unattributed = "refresco"

func (s *State) report(operation string, version int, diff map[string]Change) {
	if len(diff) == 0 {
		return
	}
	effect := &Effect{Operation: operation, At: time.Now().UTC().Format(time.RFC3339), Changed: diff}
	s.mu.Lock()
	s.lastEffect = effect
	s.mu.Unlock()
	slog.Info("world moved", "cause", operation, "changed", keys(diff))
	s.announce(map[string]any{"type": "effect", "version": version,
		"operation": effect.Operation, "at": effect.At, "changed": effect.Changed})
}

func keys(changed map[string]Change) []string {
	out := make([]string, 0, len(changed))
	for key := range changed {
		out = append(out, key)
	}
	return out
}

// --- push -------------------------------------------------------------------

// logMoves writes one line per transfer nobody here made, and returns them.
//
// The feed on the page answers "what happened" while you are looking at it; this answers it while
// you are not. A rival paying twenty-eight million for a striker is the most consequential thing
// that can happen to your plans, and until now it left no trace anywhere outside the page.
//
// Seen ids are remembered so a rebuild does not repeat the whole log, and bounded so a long season
// does not grow the set forever: the log is read newest first, so forgetting the oldest ids can
// only cost a duplicate line for something that happened weeks ago.
func (s *State) logMoves(universe *model.Universe) []model.Event {
	if universe == nil {
		return nil
	}
	s.mu.Lock()
	if s.seenMoves == nil {
		s.seenMoves = map[string]bool{}
		// The first pass only learns: logging the whole history on every restart would bury the
		// thing this exists for.
		for _, event := range universe.Activity {
			s.seenMoves[moveKey(event)] = true
		}
		s.mu.Unlock()
		return nil
	}
	fresh := make([]model.Event, 0, 4)
	for _, event := range universe.Activity {
		key := moveKey(event)
		if s.seenMoves[key] {
			continue
		}
		s.seenMoves[key] = true
		fresh = append(fresh, event)
	}
	if len(s.seenMoves) > 2000 {
		s.seenMoves = map[string]bool{}
		for _, event := range universe.Activity {
			s.seenMoves[moveKey(event)] = true
		}
	}
	s.mu.Unlock()

	for _, event := range fresh {
		fields := []any{"kind", event.Kind, "at", event.Date, "actor", event.Actor}
		if event.Player != nil {
			fields = append(fields, "player", *event.Player)
		}
		if event.Buyer != nil {
			fields = append(fields, "buyer", *event.Buyer)
		}
		if event.Seller != nil {
			fields = append(fields, "seller", *event.Seller)
		}
		if event.Amount != nil {
			fields = append(fields, "amount", int64(*event.Amount))
		}
		if event.ValueThen != nil {
			fields = append(fields, "value_then", int64(*event.ValueThen))
		}
		slog.Info("league move", fields...)
	}
	return fresh
}

// WithdrawGrace is how long a bid or offer I cancelled stays hidden while the market still lists
// it. Past that, whatever the market says wins: a cancel that never landed shows up again.
const WithdrawGrace = 5 * time.Minute

type withdrawal struct {
	marketID, playerID string
	until              time.Time
}

// Withdrawn records that I cancelled this bid or offer. Keyed by the bid itself, not the
// listing: a new offer on the same player right after the cancel is real and has to show.
func (s *State) Withdrawn(marketID, bidID, playerID string) {
	key := bidID
	if key == "" {
		key = "market:" + marketID
	}
	if marketID == "" && bidID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.withdrawn == nil {
		s.withdrawn = map[string]withdrawal{}
	}
	s.withdrawn[key] = withdrawal{marketID: marketID, playerID: playerID,
		until: time.Now().Add(WithdrawGrace)}
}

// Answered records that I accepted or declined this offer for one of my players.
func (s *State) Answered(offerID string) {
	if offerID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answered == nil {
		s.answered = map[string]time.Time{}
	}
	s.answered[offerID] = time.Now().Add(WithdrawGrace)
}

// hideWithdrawn takes my cancelled bids and answered offers off a freshly built world until the
// market catches up.
func (s *State) hideWithdrawn(universe *model.Universe, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, entry := range s.withdrawn {
		if now.After(entry.until) {
			delete(s.withdrawn, key)
		}
	}
	for key, until := range s.answered {
		if now.After(until) {
			delete(s.answered, key)
		}
	}
	for index := range universe.Players {
		player := &universe.Players[index]
		if len(s.answered) == 0 || len(player.Offers) == 0 {
			continue
		}
		kept := player.Offers[:0]
		for _, offer := range player.Offers {
			if _, gone := s.answered[offerID(offer["id"])]; !gone {
				kept = append(kept, offer)
			}
		}
		player.Offers = kept
	}
	for index := range universe.Market {
		listing := &universe.Market[index]
		if listing.MyBidID == nil {
			continue
		}
		_, gone := s.withdrawn[*listing.MyBidID]
		_, unknown := s.withdrawn["market:"+listing.MarketID]
		if gone || unknown {
			listing.MyBidID, listing.MyBid, listing.MyBidStatus = nil, nil, nil
		}
	}
}

// offerID prints an id the way the page sends it back: a JSON number as digits, never 3.7e+07.
func offerID(value any) string {
	if number, ok := value.(float64); ok && number == float64(int64(number)) {
		return fmt.Sprintf("%d", int64(number))
	}
	return fmt.Sprint(value)
}

func (s *State) withdrewFor(playerID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, entry := range s.withdrawn {
		if entry.playerID == playerID {
			return true
		}
	}
	return false
}

// trackMine notices how my bids and offers ended.
//
// Nothing else can: the API drops a refused offer without a word, so the ending only exists as the
// difference between two passes. It is written to a file because it is the kind of thing you want
// to read tomorrow -- who said no, to how much -- and by tomorrow the API remembers nothing.
// forgetSold drops the standing instructions of players who are no longer yours. The
// instruction outlives the sale it authorised otherwise: the section kept a row saying "ya no
// es tuyo" for a player sold days ago, and the count in its header counted it.
func (s *State) forgetSold(universe *model.Universe) {
	if universe == nil || len(universe.Players) == 0 {
		return
	}
	store := policies.Open(s.profile())
	armed, err := store.Load()
	if err != nil {
		return
	}
	mine := make(map[string]bool, len(universe.Players))
	owners := make(map[string]string, len(universe.Players))
	yours := 0
	for _, player := range universe.Players {
		mine[player.ID] = player.IsMine
		if player.Owner != nil {
			owners[player.ID] = *player.Owner
		}
		if player.IsMine {
			yours++
		}
	}
	// A world where nothing is yours is a world that came back short, and forgetting every
	// instruction on the strength of it would throw away amounts nobody can retype.
	if yours == 0 {
		return
	}
	gone, err := store.Forget(policies.Sold(mine, armed)...)
	if err != nil {
		slog.Error("could not forget the instructions of sold players", "reason", err.Error())
		return
	}
	s.record(gone, "siempre en mercado", "ya no es tuyo")

	// The mirror image on the buy side: a raid on somebody who is now yours is done.
	signed, err := store.Disarm(policies.Signed(mine, armed)...)
	if err != nil {
		slog.Error("could not disarm the raids of signed players", "reason", err.Error())
		return
	}
	s.record(signed, "clausulazo", "ya es tuyo")

	// And the third: a raid whose target changed hands, or has no owner to pay a clause to. Not
	// while a squad is missing: its players have no owner this pass only because it failed to load.
	if universe.UnreadSquads > 0 {
		slog.Warn("raids left armed: a squad did not load", "unread", universe.UnreadSquads)
		return
	}
	traded, err := store.Disarm(policies.Traded(owners, mine, armed)...)
	if err != nil {
		slog.Error("could not disarm the raids of traded players", "reason", err.Error())
		return
	}
	s.record(traded, "clausulazo", "el jugador ya no esta donde estaba")
}

// record writes what was taken down where the page can read it afterwards. The game keeps no
// trace of an instruction of ours, so an order cancelled in the background is a thing that
// simply stopped existing unless it is written here.
func (s *State) record(dropped []policies.Dropped, kind, why string) {
	if len(dropped) == 0 {
		return
	}
	endings := make([]outcomes.Order, 0, len(dropped))
	for _, one := range dropped {
		slog.Info("standing instruction dropped", "player", one.Name, "kind", kind, "why", why)
		ending := outcomes.Order{PlayerID: one.ID, Player: one.Name, Kind: kind,
			Outcome: "cancelada", Why: why}
		if one.Amount != nil {
			ending.Amount = *one.Amount
		}
		endings = append(endings, ending)
	}
	if err := outcomes.Open(s.profile()).AppendOrders(endings...); err != nil {
		slog.Warn("instruction endings not saved", "reason", err.Error())
	}
}

func (s *State) trackMine(universe *model.Universe) {
	// A pass with a squad missing cannot tell an accepted offer from one that lapsed, and the
	// pending list it would replace is the only memory of either: wait for a full one.
	if universe == nil || !universe.OwnershipLoaded || universe.UnreadSquads > 0 {
		return
	}

	current := map[string]outcomes.Pending{}
	listed := map[string]bool{}
	owner := map[string]string{}
	mine := map[string]bool{}
	for _, player := range universe.Players {
		if player.OwnerTeamID != nil && player.Owner != nil {
			owner[player.ID] = *player.Owner
		}
		mine[player.ID] = player.IsMine
		listing := player.MarketEntry
		if listing == nil {
			continue
		}
		listed[player.ID] = true
		if listing.MyBidID == nil || *listing.MyBidID == "" {
			continue
		}
		kind := "oferta"
		if listing.Kind == "libre" {
			kind = "puja"
		}
		seller := ""
		if listing.Seller != nil {
			seller = *listing.Seller
		}
		amount := 0.0
		if listing.MyBid != nil {
			amount = *listing.MyBid
		}
		current[player.ID] = outcomes.Pending{PlayerID: player.ID, Player: player.Name,
			Amount: amount, Kind: kind, Seller: seller}
	}

	s.mu.Lock()
	previous := s.minePending
	s.minePending = current
	s.mu.Unlock()
	if previous == nil {
		// First pass only learns, like the league log: a restart must not invent endings for
		// everything that was pending before it started.
		return
	}

	now := time.Now()
	var endings []outcomes.Ending
	for playerID, before := range previous {
		_, still := current[playerID]
		ending := outcomes.Classify(before, outcomes.Now{
			StillPending: still, Listed: listed[playerID], MineNow: mine[playerID],
			Owner: owner[playerID],
		}, now)
		if ending == nil {
			continue
		}
		if s.withdrewFor(playerID) && !mine[playerID] {
			ending.Outcome, ending.NewOwner = "retirada", ""
		}
		endings = append(endings, *ending)
		slog.Info("offer ended", "outcome", ending.Outcome, "kind", ending.Kind,
			"player", ending.Player, "amount", int64(ending.Amount), "who", ending.Who,
			"new_owner", ending.NewOwner)
	}
	if len(endings) == 0 {
		return
	}
	if err := outcomes.Open(s.profile()).Append(endings...); err != nil {
		slog.Error("could not save how the offers ended", "reason", err.Error())
	}
}

// moveKey identifies an event. The log has no id of its own for every type, so the key is what
// makes two lines the same line.
func moveKey(event model.Event) string {
	player := ""
	if event.PlayerID != nil {
		player = *event.PlayerID
	}
	amount := ""
	if event.Amount != nil {
		amount = fmt.Sprintf("%.0f", *event.Amount)
	}
	return fmt.Sprintf("%s|%d|%s|%s|%s", event.Date, event.TypeID, event.User1, player, amount)
}

// RenderStamp identifies the current contents of the world, with the version it was taken at.
// Two calls with the same key must render the same page, which is what makes caching it safe;
// a page drawn for the same version differs from the current one only in what no rebuild
// announces.
func (s *State) RenderStamp() (string, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fmt.Sprintf("%d.%d", s.version, s.revision), s.version
}

// Patch changes the world in place and tells everybody at once.
//
// It exists because a full rebuild takes about five seconds against the API, and after a write
// the person is looking at the screen waiting for the one thing they just did. The write path
// knows exactly what changed — this offer is gone, that bid is now this much — so it says so
// immediately and lets the rebuild confirm it afterwards. The apply function returns whether
// it changed anything, so a patch that matched nothing does not fake an update.
//
// apply gets a copy, never the published world: readers hold that pointer without the lock.
func (s *State) Patch(cause string, apply func(*model.Universe) bool) bool {
	s.mu.Lock()
	if s.universe == nil {
		s.mu.Unlock()
		return false
	}
	patched := cloneForPatch(s.universe)
	changed := apply(patched)
	if changed {
		s.universe = patched
		s.revision++
		s.version++
	}
	version := s.version
	s.mu.Unlock()

	if !changed {
		return false
	}
	slog.Info("world patched", "cause", cause, "version", version)
	s.announce(map[string]any{"type": "state", "version": version,
		"generated_at": time.Now().UTC().Format(time.RFC3339)})
	return true
}

// Redraw moves the page without moving the world: something the page reads from outside it has
// landed, the futbolfantasy pages filled in behind a page already drawn. The page cache is drawn
// again before an open tab is told, while the version stays put, so a tab opened meanwhile is
// served the page there is at once.
func (s *State) Redraw(message map[string]any) {
	s.mu.Lock()
	if s.universe == nil {
		s.mu.Unlock()
		return
	}
	s.revision++
	message["version"] = s.version
	s.mu.Unlock()
	s.announce(message)
}

// cloneForPatch copies what a patch may touch: the players with their offers, and the market
// with each player's listing pointing into the copy.
func cloneForPatch(universe *model.Universe) *model.Universe {
	clone := *universe
	clone.Market = slices.Clone(universe.Market)
	listingAt := make(map[*model.Listing]int, len(universe.Market))
	for index := range universe.Market {
		listingAt[&universe.Market[index]] = index
	}
	clone.Players = slices.Clone(universe.Players)
	for index := range clone.Players {
		player := &clone.Players[index]
		player.Offers = slices.Clone(player.Offers)
		if player.MarketEntry == nil {
			continue
		}
		if at, ok := listingAt[player.MarketEntry]; ok {
			player.MarketEntry = &clone.Market[at]
		} else {
			listing := *player.MarketEntry
			player.MarketEntry = &listing
		}
	}
	return &clone
}

// SetWarm hands over the page render. Optional: without it everything still works, only the
// first request after a change pays for the render.
func (s *State) SetWarm(warm func()) {
	s.mu.Lock()
	s.warm = warm
	s.mu.Unlock()
}

// announce warms the page and only then says there is something new, so the browser's refresh
// lands on a cache that is already built.
func (s *State) announce(message map[string]any) {
	// Warming is for whoever is watching. With nobody connected, publishing goes nowhere and
	// rendering would be four seconds of a Raspberry's CPU spent on a page no one asked for.
	s.mu.RLock()
	warm, watched := s.warm, len(s.subs) > 0
	s.mu.RUnlock()
	if warm == nil || !watched {
		s.publish(message)
		return
	}
	go func() {
		warm()
		s.publish(message)
	}()
}

func (s *State) Subscribe() chan []byte {
	channel := make(chan []byte, 8)
	s.mu.Lock()
	first := len(s.subs) == 0
	s.subs[channel] = true
	nudged := s.nudged
	s.mu.Unlock()
	if first && nudged != nil {
		nudged("se ha abierto la pagina")
	}
	return channel
}

func (s *State) Unsubscribe(channel chan []byte) {
	s.mu.Lock()
	delete(s.subs, channel)
	s.mu.Unlock()
}

func (s *State) Watchers() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subs)
}

func (s *State) publish(message map[string]any) {
	blob, err := json.Marshal(message)
	if err != nil {
		return
	}
	s.mu.RLock()
	channels := make([]chan []byte, 0, len(s.subs))
	for channel := range s.subs {
		channels = append(channels, channel)
	}
	s.mu.RUnlock()

	for _, channel := range channels {
		select {
		case channel <- blob:
		default: // a browser that cannot keep up will catch up on its next poll
		}
	}
}

// Health is what /healthz answers.
type Health struct {
	Status      string  `json:"status"`
	Version     int     `json:"version"`
	GeneratedAt *string `json:"generated_at"`
	AgeSeconds  *int    `json:"age_seconds"`
	Runs        int     `json:"runs"`
	Subscribers int     `json:"subscribers"`
	LastError   *string `json:"last_error"`
	LastEffect  *Effect `json:"last_effect"`
	Frozen      bool    `json:"frozen"`
	// Building is how far a build in course has got, for a page waiting on the first one.
	Building *model.Progress `json:"building,omitempty"`
	// Started tells a page waiting on a restart that the process answering is the new one.
	Started string `json:"started"`
	// Loading is true until the first build is over, and every write is refused while it is.
	Loading bool `json:"loading"`
	// Preview is the stage of the cold start a page waiting on it can show, 0 without one.
	Preview int `json:"preview"`
}

var started = time.Now().UTC().Format(time.RFC3339Nano)

const staleGrace = 30 * time.Minute

func (s *State) Health() Health {
	s.mu.RLock()
	defer s.mu.RUnlock()
	health := Health{Version: s.version, Runs: s.runs, Subscribers: len(s.subs),
		LastEffect: s.lastEffect, Status: "degraded", Frozen: httpx.Frozen, Started: started,
		Loading: s.universe == nil}
	if s.preview != nil {
		health.Preview = s.preview.Stage
		if s.universe != nil {
			health.Preview = model.PreviewComplete
		}
	}
	if !s.generatedAt.IsZero() {
		stamp := s.generatedAt.UTC().Format(time.RFC3339)
		age := time.Since(s.generatedAt)
		seconds := int(age.Seconds())
		health.GeneratedAt, health.AgeSeconds = &stamp, &seconds
		switch {
		case age > staleGrace:
			health.Status = "degraded"
		case s.lastError != "":
			health.Status = "stale"
		default:
			health.Status = "ok"
		}
	}
	if s.lastError != "" {
		reason := s.lastError
		health.LastError = &reason
	}
	if current, building := model.CurrentProgress(); building {
		health.Building = &current
	}
	return health
}

func (s *State) LastFull() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastFull
}
