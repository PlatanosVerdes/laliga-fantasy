// Command fantasy is the Go engine. During the port it exists to be compared against
// the Python implementation: every subcommand here has a counterpart in fantasy.py, and
// the point is that they agree.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/advice"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/auth"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/cli"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/dismissed"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/eleven"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/engine"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/forecast"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/futbolfantasy"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/httpx"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/matching"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/necroporra"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/outcomes"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/render"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/rewards"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/rules"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/server"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/services"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/spend"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/state"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/writes"
)

// buildVersion is stamped at compile time with the tag the image was built from
// (-X main.buildVersion=...). Unstamped it says so, which is what a local build is.
var buildVersion = "local"

func main() {
	level := slog.LevelWarn
	args := os.Args[1:]
	var rest []string
	for _, arg := range args {
		switch arg {
		case "-v", "--verbose":
			level = slog.LevelDebug
		case "-q", "--quiet":
			level = slog.LevelError
		default:
			rest = append(rest, arg)
		}
	}
	// In a container the collector reads stdout, so emit JSON there instead of the terminal
	// format, and at info rather than warn: a log that only speaks when something breaks
	// cannot tell you what it was doing when it broke. Vector picks it up from the docker
	// source with no extra config.
	if asJSON := strings.ToLower(os.Getenv("FANTASY_LOG_JSON")); asJSON == "1" ||
		asJSON == "true" || asJSON == "yes" {
		if level > slog.LevelInfo {
			level = slog.LevelInfo
		}
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout,
			&slog.HandlerOptions{Level: level})))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr,
			&slog.HandlerOptions{Level: level})))
	}

	if len(rest) == 0 {
		printUsage()
		os.Exit(2)
	}

	var err error
	switch rest[0] {
	case "auth":
		err = cmdAuth(rest[1:])
	case "cache":
		err = cmdCache()
	case "probe":
		err = cmdProbe(rest[1:])
	case "serve":
		err = cmdServe(rest[1:])
	case "model":
		err = cmdModel(rest[1:])
	case "wake":
		err = cmdWake(rest[1:])
	case "plan":
		err = cmdPlan(rest[1:])
	case "advise-json":
		err = cmdAdviseJSON(rest[1:])
	case "match":
		err = cmdMatch(rest[1:])
	case "scrape":
		err = cmdScrape(rest[1:])
	case "squad":
		err = cmdSquad(rest[1:])
	case "market":
		err = cmdMarket(rest[1:])
	case "advise":
		err = cmdAdvise(rest[1:])
	case "standings":
		err = cmdStandings(rest[1:])
	case "activity":
		err = cmdActivity(rest[1:])
	case "player":
		err = cmdPlayer(rest[1:])
	case "fav":
		err = cmdFav(rest[1:])
	case "always":
		err = cmdAlways(rest[1:])
	case "raid":
		err = cmdRaid(rest[1:])
	case "reward":
		err = cmdReward(rest[1:])
	case "usage":
		err = cmdUsage(rest[1:])
	case "lineup":
		err = cmdLineup(rest[1:])
	case "rules":
		err = cmdRules(rest[1:])
	case "leagues":
		err = cmdLeagues(rest[1:])
	case "report":
		err = cmdReport(rest[1:])
	case "page":
		err = cmdPage(rest[1:])
	case "checks":
		err = cmdChecks()
	case "calls":
		err = cmdCalls()
	case "paths":
		err = cmdPaths()
	default:
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, strings.TrimSpace(`
uso: fantasy [-v|-q] <comando>

  squad         tu plantilla
  market        ranking del mercado
  advise        que hacer: pujar, vender, clausulas, ofertas
  standings     poder de compra de la liga
  activity      movimientos de la liga
  player <n>    la ficha de un jugador
  fav           favoritos
  always        instrucciones permanentes (siempre en mercado)
  raid          clausulazos programados
  reward        la recompensa diaria: cuanto queda y --claim para cobrarla
  usage         que se mira y que se toca en la pagina, --days N
  lineup        quien sale, quien no puede jugar y --fix para arreglarlo
  leagues       tus ligas
  rules         las normas de tu liga (plazo de venta y acuerdos)
  report        la pagina, a un fichero
  serve         el motor: pagina, API, SSE y refresco
  auth          browser, code y status: la sesion
  cache         tamano de la cache
  probe         las dos peticiones del detector de cambios, y su huella
  serve         el motor: API JSON, SSE y refresco por vencimientos
  model --json  volcar el modelo, para compararlo con el de Python
  wake <p.json> <now> [tick] [last_full] [watched]
                que haria el planificador con ese payload, para comparar
  calls         la peticion que construiria cada operacion, sin enviarla
  checks        que aceptaria y que rechazaria la guardia, caso por caso
  plan <players.json> [saldo]   que harian las instrucciones permanentes
  advise-json <universe.json> <saldo>   los cubos de consejo en JSON, para comparar
  match <players.json> <ffmarket.json> <teams.json>   emparejar las dos fuentes
  scrape <que> <fichero.html>   parsear una pagina de futbolfantasy y volcarla en JSON
  report [--output f] [--generado t]   la pagina, desde el modelo propio
  page <dump.json> <generado> [liga]   la pagina entera, desde un volcado
  paths         donde vive cada cosa
`))
}

// cmdServe runs the engine and the HTTP surface.
func cmdServe(args []string) error {
	askLeague = true
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	host := flags.String("host", "0.0.0.0", "interfaz")
	port := flags.Int("port", 8000, "puerto")
	accessPort := flags.Int("access-port", 0,
		"puerto para el tunel de Cloudflare: exige el token de Access (FANTASY_ACCESS_TEAM_DOMAIN y FANTASY_ACCESS_AUD)")
	// Accepts "90s", "2m" and a bare number of seconds, because the deployed command line
	// has always been written the second way.
	interval := flags.String("interval", services.Format(defaultPoll),
		"cadencia base del sondeo (FANTASY_POLL_INTERVAL y el panel mandan sobre ella)")
	readOnly := flags.Bool("read-only", false, "no ejecutar ninguna escritura")
	noAuto := flags.Bool("no-auto", false,
		"mostrar las instrucciones permanentes sin ejecutarlas")
	rehearse := flags.Bool("rehearse", false,
		"ensayo: las operaciones se confirman y se ven hechas, pero no se envia nada a LaLiga")
	deep := flags.Bool("deep", false,
		"leer la ficha de futbolfantasy de los candidatos sin historico")
	if err := flags.Parse(args); err != nil {
		return err
	}
	tick, err := parseInterval(*interval)
	if err != nil {
		return err
	}
	access := server.Access{Port: *accessPort,
		TeamDomain: os.Getenv("FANTASY_ACCESS_TEAM_DOMAIN"), Audience: os.Getenv("FANTASY_ACCESS_AUD")}
	if err := access.Validate(); err != nil {
		return err
	}
	tickFromFlag := false
	flags.Visit(func(given *flag.Flag) { tickFromFlag = tickFromFlag || given.Name == "interval" })
	clocks := services.Open(config.Default(), serviceJobs(tick, tickFromFlag)...)
	allowWrites := !*readOnly
	rehearsal := *rehearse && allowWrites
	if rehearsal {
		*noAuto = true
	}

	var (
		mu       sync.Mutex
		leagueID string
		teamID   string
		member   *api.Member
	)
	// Resolved on first use rather than at startup: a fresh deploy has no settings.json and
	// no session either, and the whole point of the setup page is to be reachable anyway.
	ensureLeague := func() (string, string, error) {
		mu.Lock()
		defer mu.Unlock()
		if leagueID != "" && teamID != "" {
			return leagueID, teamID, nil
		}
		league, team, err := resolveLeague("")
		if err != nil {
			return "", "", err
		}
		leagueID, teamID = league, team
		return league, team, nil
	}
	ensureMember := func() (*api.Member, error) {
		league, team, err := ensureLeague()
		if err != nil {
			return nil, err
		}
		mu.Lock()
		known := member
		mu.Unlock()
		if known != nil {
			return known, nil
		}
		built, err := api.AccountOf(config.Default()).Member(league, team)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		if member == nil {
			member = built
		}
		return member, nil
	}

	world := state.New(config.Default, func() (*model.Universe, error) {
		member, err := ensureMember()
		if err != nil {
			return nil, err
		}
		universe, err := model.BuildLive(member, loadState(member.LeagueID()), 2*time.Hour)
		if err != nil {
			return nil, err
		}
		model.Reached("Detalle de candidatos", 0, 1)
		if *deep {
			shortlist := make([]*model.Player, 0, len(universe.Players))
			for index := range universe.Players {
				shortlist = append(shortlist, &universe.Players[index])
			}
			sort.SliceStable(shortlist, func(one, two int) bool {
				return shortlist[one].Value > shortlist[two].Value
			})
			if model.DeepEnrich(shortlist, 20, 2*time.Hour) > 0 {
				model.ApplyScores(universe.Players)
			}
		}
		model.Reached("Preparando la página", 0, 1)
		now := time.Now()
		if err := model.OpenClauses(config.Default()).Mark(universe, now); err != nil {
			slog.Warn("clausulazos not marked", "reason", err.Error())
		}
		forecasts, err := forecast.Open(config.Default()).Record(universe, now)
		if err != nil {
			slog.Warn("forecast log not written", "reason", err.Error())
		}
		if review := forecast.Summarize(forecasts, universe, now); review != nil {
			universe.ForecastReview = review
		}
		return universe, nil
	})

	guard := writes.GuardOf(ensureMember)
	guard.Rehearsal = rehearsal
	guard.Cash = func(team string) (int64, error) {
		member, err := ensureMember()
		if err != nil {
			return 0, err
		}
		if team != member.TeamID() {
			return 0, fmt.Errorf("el saldo del equipo %s no es de este jugador", team)
		}
		money, err := member.At(httpx.Write).Money(time.Minute)
		if err != nil {
			return 0, err
		}
		return int64(money.TeamMoney), nil
	}
	// The clause window comes from the calendar, so the refusal can be given here with the hour
	// it reopens instead of arriving from the API in English and without one.
	guard.Clauses = func() *writes.Window {
		window := world.ClauseWindow(time.Now())
		return &writes.Window{Open: window.Open, OpensAt: window.OpensAt}
	}
	guard.Loading = world.Loading
	guard.Squad = func() *writes.Squad { return squadOf(world.Universe()) }
	guard.Paid = func(name string, amount int64) {
		if guard.Rehearsal || !spend.Unlogged[name] {
			return
		}
		member, err := ensureMember()
		if err == nil {
			err = spend.Open(config.Default()).Add(member.LeagueID(), float64(amount))
		}
		if err != nil {
			slog.Warn("unlogged spend not recorded", "operation", name, "reason", err.Error())
		}
	}

	// The daily reward: 100.000 that no rival is competing for, and the only way to lose it is
	// to forget. It does not go through the standing instructions because it authorises nothing
	// and spends nothing — there is no amount and no limit to agree on, only a day.
	claimReward := func() {
		if !allowWrites || *noAuto || world.Loading() {
			return
		}
		member, err := ensureMember()
		if err != nil || rewards.Open(config.Default()).ClaimedToday(member.LeagueID()) {
			return
		}
		acting, league := member.At(httpx.Write), member.LeagueID()
		catalogue, err := acting.Global().DailyRewards(time.Hour)
		if err != nil {
			slog.Warn("daily reward catalogue unreadable", "reason", err.Error())
			return
		}
		limit := api.DailyLimit(catalogue)
		status, err := acting.DailyRewardStatus()
		switch {
		case errors.Is(err, api.ErrRewardTaken):
			// Claimed from the phone, most likely. Stamped so the rest of the day is quiet.
			if err := rewards.Open(config.Default()).Stamp(league); err != nil {
				slog.Warn("daily reward stamp failed", "reason", err.Error())
			}
			return
		case err != nil:
			slog.Warn("daily reward unreadable", "reason", err.Error())
			return
		case status.Redeemed >= limit:
			if err := rewards.Open(config.Default()).Stamp(league); err != nil {
				slog.Warn("daily reward stamp failed", "reason", err.Error())
			}
			return
		}

		before := 0.0
		if money, err := acting.Money(0); err == nil {
			before = money.TeamMoney
		}
		// One attempt per reward left, then the stamp: a claim that answers 200 without moving
		// the counter must not be repeated every cycle.
		for claimed := status.Redeemed; claimed < limit; claimed++ {
			if _, err := guard.Automatic("claim_daily_reward", writes.Args{},
				writes.Player{Name: "recompensa diaria"}, allowWrites); err != nil {
				slog.Warn("daily reward not claimed", "reason", err.Error())
				return
			}
		}
		if err := rewards.Open(config.Default()).Stamp(league); err != nil {
			slog.Warn("daily reward stamp failed", "reason", err.Error())
		}
		// The claim answers no amount, so what it was worth is the difference in the balance.
		gained := 0.0
		if money, err := acting.Money(0); err == nil && before > 0 {
			gained = money.TeamMoney - before
		}
		slog.Info("daily reward claimed", "league", league, "amount", int64(gained))
	}

	// The lineup. A formation that seats ten of your eleven, or a starter who cannot play, is
	// points thrown away, and this is the one write that costs nothing and is undone by another
	// write of the same kind.
	//
	// It moves only when more of your eleven would actually be on the pitch afterwards. A lineup
	// that already fields eleven who can play is left exactly as it is, whatever the bench looks
	// like: this exists to fix a hole, not to overrule what you picked.
	fixLineup := func() {
		if !allowWrites || *noAuto {
			return
		}
		universe := world.Universe()
		if universe == nil {
			return
		}
		member, err := ensureMember()
		if err != nil {
			return
		}
		acting := member.At(httpx.Write)
		squad, missing := myEleven(universe)
		// Placing ten of eleven would bench somebody for the sake of a field the feed did not
		// send. Better to leave the lineup alone and say why.
		if len(squad) == 0 || missing > 0 {
			if missing > 0 {
				slog.Warn("lineup left alone", "reason", "player_team_id missing",
					"players", missing)
			}
			return
		}
		saved, was, err := savedLineup(acting)
		if err != nil {
			slog.Warn("lineup unreadable", "reason", err.Error())
			return
		}
		// No shape means the payload was not understood, and a lineup nobody could read is not
		// one to overwrite: without this a parsing change would re-save the same eleven every
		// cycle for ever.
		if was == "" {
			slog.Warn("lineup left alone", "reason", "the saved formation came back empty")
			return
		}
		playing := eleven.Playable(saved, squad)
		best, complete := eleven.Best(squad)
		if best.Starters() <= playing {
			return
		}
		if _, err := guard.Automatic("save_lineup", writes.Args{Goalkeeper: best.Keeper,
			Defender: best.Defence, Midfield: best.Middle, Striker: best.Attack,
			Formation: best.Shape.Numbers()},
			writes.Player{Name: "tu alineacion"}, allowWrites); err != nil {
			slog.Warn("lineup not saved", "reason", err.Error())
			return
		}
		slog.Info("lineup fixed", "from", was, "to", best.Shape.Name,
			"was_playing", playing, "now", best.Starters(), "complete", complete)
	}

	// Automatic execution of the standing instructions. Off in read-only and with --no-auto; on
	// otherwise, because an instruction exists precisely to fire while nobody is watching.
	automate := func(cause string) {
		if !allowWrites || *noAuto {
			return
		}
		universe := world.Universe()
		if universe == nil {
			return
		}
		armed, err := policies.Open(config.Default()).Load()
		if err != nil || len(armed) == 0 {
			return
		}
		// A booked shield whose hour went by unbought would hold up the ones queued behind it.
		for id, policy := range armed {
			if when, err := time.Parse(time.RFC3339, text(policy.ShieldAt)); err == nil &&
				time.Since(when) > policies.ShieldGrace {
				if err := policies.Open(config.Default()).AdvanceShield(id); err != nil {
					slog.Warn("stale shield not dropped", "reason", err.Error())
				}
			}
			if when, err := time.Parse(time.RFC3339, text(policy.RaiseAt)); err == nil &&
				time.Since(when) > policies.RaiseGrace {
				endRaise(id, policy.Name, number(policy.RaiseAmount), "cancelada",
					"su hora paso sin poder subirla")
			}
		}
		if armed, err = policies.Open(config.Default()).Load(); err != nil || len(armed) == 0 {
			return
		}
		member, err := ensureMember()
		if err != nil {
			return
		}
		league := member.LeagueID()
		cash := 0.0
		if money, err := member.At(httpx.Write).Money(time.Minute); err == nil {
			cash = money.TeamMoney
		}
		rows := playerRows(universe)

		// Waking early is only useful if the payment lands just *after* the unlock. The engine
		// wakes two seconds before, when the clause is still locked and the API would refuse it,
		// so the wait is spent here: sleep out the last seconds and fire on the other side of the
		// instant. Bounded, because sleeping inside the cycle is only defensible for seconds.
		if wait, why := untilNextInstant(rows, armed,
			world.ClauseWindow(time.Now())); wait > 0 {
			slog.Info("waiting for the instant", "seconds", wait.Seconds(), "why", why)
			time.Sleep(wait)
		}

		// The lock state has to be judged against now, not against the last rebuild: read with
		// the numbers from the previous cycle the plan would still say "esperando" and the raid
		// would be lost by the width of a rebuild.
		now := time.Now()
		for _, row := range rows {
			if until := text(row["clause_locked_until"]); until != "" {
				if when, err := time.Parse(time.RFC3339, until); err == nil {
					hours := when.Sub(now).Hours()
					row["clause_hours_left"] = hours
					row["clause_locked"] = hours > 0
				}
			}
			// Same for a shield: one scheduled for the minute the last one lapses would read the
			// old one as still on and stand down.
			if until := text(row["shielded_until"]); until != "" {
				if when, err := time.Parse(time.RFC3339, until); err == nil {
					row["shielded"] = when.After(now)
				}
			}
		}

		// The guard checks a write against the player, and unattended writes have to be checked
		// against the same fields the manual ones are: the league hold rule lives there.
		byID := make(map[string]map[string]any, len(rows))
		for _, row := range rows {
			byID[text(row["id"])] = row
		}
		house := rules.Open(config.Default()).For(league)

		// An expired listing is no listing, and the plan is the one that knows it now: the rule
		// used to be applied to these rows here, where only the acting half could see it.
		shields := policies.ShieldPlan(rows, armed, now, func(at time.Time) (int, bool) {
			round, used, ok := world.ShieldQuota(at)
			return round.Week, ok && len(used) >= schedule.ShieldsPerRound
		})
		shields = append(shields, policies.AutoShieldPlan(rows, armed, world.ShieldRoom(now))...)
		// A booked raise defends what is already mine at an hour picked for it, so it is paid first.
		spending := policies.RaisePlan(rows, armed, cash, now)
		spending = append(spending, policies.RaidPlan(rows, armed, cash-policies.Spent(spending),
			clauseWindow(universe.Schedule))...)
		done := policies.Enforce(policies.Plan(rows, armed, now), spending, shields,
			func(operation string, action policies.Row) error {
				args := automaticArgs(action)
				if operation == "raise_clause" {
					held, err := member.At(httpx.Write).HoldsSlot(args.PlayerTeamID)
					if err != nil {
						return fmt.Errorf("no he podido releer tu plantilla: %w", err)
					}
					if !held {
						return fmt.Errorf("%s ya no es tuyo", text(action["name"]))
					}
				}
				who := automaticPlayer(byID[text(action["player_id"])], house.HoldExceptions)
				if who.Name == "" {
					who.Name = text(action["name"])
				}
				if operation != "raise_clause" {
					_, err := guard.Automatic(operation, args, who, allowWrites)
					return err
				}
				// Taken down before paying, so a booking that fails to clear afterwards cannot pay twice.
				id, store := text(action["player_id"]), policies.Open(config.Default())
				booking := armed[id]
				if err := store.Clear(id, "raise"); err != nil {
					return fmt.Errorf("no he podido retirar la subida programada: %w", err)
				}
				if _, err := guard.Automatic(operation, args, who, allowWrites); err != nil {
					if _, restore := store.Set(id, func(policy *policies.Policy) {
						policy.RaiseAt, policy.RaiseAmount = booking.RaiseAt, booking.RaiseAmount
					}); restore != nil {
						slog.Warn("raise booking not restored", "reason", restore.Error())
					}
					return err
				}
				return nil
			})
		if len(done) == 0 {
			return
		}
		for _, action := range done {
			slog.Info("automatic action", "detail", policies.Describe(action), "cause", cause)
			// The shield is an appointment, not a state: once bought it makes way for the next
			// one booked, and left armed it would be bought again on the next cycle.
			if text(action["operation"]) == "shield_player" && truthyValue(action["ok"]) &&
				!truthyValue(action["auto_shield"]) {
				store := policies.Open(config.Default())
				if err := store.AdvanceShield(text(action["player_id"])); err != nil {
					slog.Warn("shield instruction not cleared", "reason", err.Error())
				}
			}
			if text(action["operation"]) == "raise_clause" && truthyValue(action["ok"]) {
				recordRaise(text(action["player_id"]), text(action["name"]),
					number(action["amount"]), "subida", "llego su hora")
			}
			// A clausulazo that went through is the one ending worth keeping: the instruction
			// disappears on the next sweep, and with nothing written the section would show
			// only that he is suddenly yours.
			if text(action["operation"]) == "pay_clause" && truthyValue(action["ok"]) {
				if err := outcomes.Open(config.Default()).AppendOrders(outcomes.Order{
					PlayerID: text(action["player_id"]), Player: text(action["name"]),
					Kind: "clausulazo", Outcome: "pagada", Amount: number(action["amount"]),
					Why: "se libero la clausula y seguia por debajo de tu limite",
				}); err != nil {
					slog.Warn("instruction ending not saved", "reason", err.Error())
				}
			}
		}
		// The world moved because we moved it: rebuild so the page tells the truth.
		if err := world.RefreshWith("automatico", true); err != nil {
			slog.Error("rebuild after automatic actions failed", "reason", err.Error())
		}
	}

	var probeParts map[string]string
	engineRef := engine.New(engine.Deps{
		Payload:  world.SchedulePayload,
		LastFull: world.LastFull,
		Watchers: world.Watchers,
		Tick:     tick,
		Cadence:  cadenceOf(clocks),
		Rebuild: func(cause string) error {
			// Act first, rebuild after. A clause raid is a race decided in seconds, and a full
			// rebuild takes several: the instructions already know the amount and the limit from
			// the previous cycle, and the lock is judged against the clock.
			claimReward()
			if cause == "traspaso" {
				// The log moved: the world the instructions would read is already wrong, and an
				// instruction on a player who is no longer ours fails or does the wrong thing.
				if err := world.Refresh(cause); err != nil {
					return err
				}
				automate(cause)
			} else {
				automate(cause)
				if err := world.Refresh(cause); err != nil {
					return err
				}
			}
			// After the rebuild, not before. A signing or a sale from this very cycle has to be
			// in the squad the eleven is judged against, and unlike a clause raid a lineup is
			// never a race: nobody is competing for it.
			fixLineup()
			return nil
		},
		Invalidate: func(tags ...string) {
			if member, err := ensureMember(); err == nil {
				member.Invalidate(tags...)
			}
		},
		Probe: func() (bool, []string, error) {
			member, err := ensureMember()
			if err != nil {
				return false, nil, err
			}
			probing := member.At(httpx.Probe)
			events, err := probing.League().ActivityRaw(0, 0, true)
			if err != nil {
				return false, nil, err
			}
			listings, err := probing.MarketRaw(0, true)
			if err != nil {
				return false, nil, err
			}
			parts := schedule.ProbeParts(events, listings)
			var moved []string
			for half, digest := range parts {
				if probeParts[half] != digest {
					moved = append(moved, half)
				}
			}
			probeParts = parts
			return len(moved) > 0, moved, nil
		},
	})

	trackServices(clocks, engineRef, world.LastFull)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// boot is everything that needs a session: the first build, the probe seed and the loop.
	// Called at startup when there is one, and from the setup page when one arrives.
	var once sync.Once
	// The panel is made further down; the first build waits for it to draw the page.
	var warmPage func()
	panelMade := make(chan struct{})
	boot := func() {
		once.Do(func() {
			// The bar covers drawing the page too: a page waiting on the build reloads into a
			// panel already drawn, not into seconds of a blank one.
			model.StartProgress()
			// My squad, then the market, then the rivals, each shown as soon as it is read. The
			// build after it finds those answers in the cache and produces the same world.
			if member, err := ensureMember(); err == nil {
				if err := model.BuildPreview(member.Global(), member.League(), member,
					world.ShowPreview); err != nil {
					slog.Warn("preview stopped", "reason", err.Error())
				}
			}
			if err := world.Refresh("arranque"); err != nil {
				slog.Error("first build failed", "reason", err.Error())
			} else {
				<-panelMade
				warmPage()
			}
			model.EndProgress()
			// Seed the probe from what the first rebuild already read, so the loop does not
			// begin by asking the API to confirm data it is holding.
			if member, err := ensureMember(); err == nil {
				probing := member.At(httpx.Probe)
				if events, err := probing.League().ActivityRaw(0, time.Minute, false); err == nil {
					if listings, err := probing.MarketRaw(time.Minute, false); err == nil {
						probeParts = schedule.ProbeParts(events, listings)
					}
				}
			}
			go engineRef.Run(ctx)
			world.OnFirstWatcher(engineRef.Nudge)
		})
	}

	switch {
	case server.HasSession() && config.League != "":
		// In the background: the page answers at once, with the build's progress, instead of
		// refusing every connection for the minute a cold build takes.
		go boot()
	case server.HasSession():
		// An account with no league chosen: one league is chosen for it, several are asked.
		if leagues, err := listLeagues(api.AccountOf(config.Default())); err != nil {
			slog.Error("leagues unreadable", "reason", err.Error())
		} else if len(leagues) == 1 {
			if err := config.SetActive(config.Account, leagues[0].ID); err == nil {
				restart()
			}
		} else {
			fmt.Println("Varias ligas: elige una en la pagina.")
		}
	default:
		if _, err := auth.For(config.Default().Account).Load(); err != nil {
			slog.Error("session unreadable", "reason", err.Error())
		}
		fmt.Println("Sin sesion: abre la pagina y pega el login.")
	}
	if *noAuto {
		fmt.Println("--no-auto: las instrucciones se muestran pero no se ejecutan.")
	}
	if !allowWrites {
		fmt.Println("--read-only: no se ejecutara ninguna escritura.")
	}

	// Three modes, and the page says which one it is running in: what it may do is not something
	// to guess from whether a button works.
	mode := "auto"
	switch {
	case !allowWrites:
		mode = "solo lectura"
	case rehearsal:
		mode = "ensayo"
		fmt.Println("--rehearse: nada de lo que confirmes llega a LaLiga.")
	case *noAuto:
		mode = "manual"
	}
	fmt.Printf("Modo: %s\n", mode)

	league, team, _ := currentLeague(&mu, &leagueID, &teamID)
	knownLeague := func() (string, string) {
		mu.Lock()
		defer mu.Unlock()
		return leagueID, teamID
	}
	necroCfg := necroporra.Open(config.Default()).Load()
	panel := server.New(world, server.Options{
		Host: *host, Port: *port, AllowWrites: allowWrites, Mode: mode, Rehearse: rehearsal,
		Nudge: engineRef.Nudge, Check: engineRef.CheckNow, Refresh: world.RefreshWith,
		Global: api.NewGlobal().At(httpx.Interactive),
		Account: func() *api.Account {
			return api.AccountOf(config.Default()).At(httpx.Interactive)
		},
		Member: func() *api.Member {
			if league, team := knownLeague(); league == "" || team == "" {
				return nil
			}
			member, err := ensureMember()
			if err != nil {
				return nil
			}
			return member.At(httpx.Interactive)
		},
		Guard: guard, LeagueID: league, MyTeamID: team,
		Identity:       knownLeague,
		Profile:        config.Default,
		HoldExceptions: rules.Open(config.Default()).For(league).HoldExceptions,
		MaxDebtPct:     rules.Open(config.Default()).For(league).MaxDebtPct,
		NecroCookie:    necroCfg.Cookie,
		NecroAction:    necroCfg.ActionID,
		NecroGameweek:  necroCfg.Gameweek,
		Settle: func(cause string) {
			// Force it: a write whose effect the fingerprint cannot see still has to make
			// the page react, or the click looks like it did nothing.
			if err := world.Settle(cause, writes.Moves(cause)); err != nil {
				slog.Error("settle failed", "cause", cause, "reason", err.Error())
			}
		},
		Adopted: boot,
		Restart: restart,
		Leagues: func() ([]server.LeagueChoice, error) {
			return listLeagues(api.AccountOf(config.Default()).At(httpx.Interactive))
		},
		Services: clocks,
		Access:   access,
		Allow:    os.Getenv("FANTASY_ALLOW"),
		// The page is rendered on demand from whatever the last rebuild left, so a slow
		// refresh never blocks a request and a failed one still serves the last good world.
		Page: func() server.Rendered {
			universe := world.Universe()
			if universe == nil {
				return server.Rendered{}
			}
			member, err := ensureMember()
			if err != nil {
				return server.Rendered{}
			}
			document, err := buildDocument(universe, member.At(httpx.Interactive), "", mode)
			if err != nil {
				slog.Error("render failed", "reason", err.Error())
				return server.Rendered{
					HTML: "<title>Error</title><p>No he podido construir la pagina.</p>"}
			}
			page, views := document.Render()
			server.Rendering.Reached("Dibujando la página", 1, 1)
			return server.Rendered{HTML: page, Views: views}
		},
	})
	// The side game's safety net: on auto, if the round is about to close and you have not
	// voted, cast the two weakest for you. Manual and read-only never act on their own.
	if allowWrites && !*noAuto && necroCfg.CanVote() {
		go autoNecroVote(necroCfg, world.Universe, func() string {
			_, team := knownLeague()
			return team
		})
	}

	stored, fresh := futbolfantasy.LoadDetails()
	slog.Info("ceilings loaded", "file", futbolfantasy.StoreFile(), "stored", stored,
		"fresh", fresh, "ttl", futbolfantasy.CeilingTTL.String())
	detailFill = &advice.Filler{
		Stored: futbolfantasy.StoredDetail,
		Fetch:  futbolfantasy.FetchDetail,
		Landed: func(batch advice.Batch) {
			world.Redraw(map[string]any{"type": "details", "players": batch.Players,
				"done": batch.Done, "total": batch.Total, "over": batch.Over})
		},
	}

	// Nobody is told about a change until the page for it exists: rendering costs about four
	// seconds here, and the browser was the one paying for it after every write.
	world.SetWarm(panel.Warm)
	warmPage = panel.Warm
	close(panelMade)
	return panel.ListenAndServe()
}

// currentLeague reads the ids the server was started with, if they are already known. The
// server re-reads nothing: on a fresh deploy they arrive with the session, and the process is
// restarted by the container as soon as anything else changes.
func currentLeague(mu *sync.Mutex, leagueID, teamID *string) (string, string, error) {
	mu.Lock()
	defer mu.Unlock()
	if *leagueID == "" {
		league, team, err := resolveLeague("")
		if err != nil {
			return "", "", err
		}
		*leagueID, *teamID = league, team
	}
	return *leagueID, *teamID, nil
}

// parseInterval accepts a Go duration or a bare number of seconds.
func parseInterval(value string) (time.Duration, error) {
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
		return time.Duration(seconds) * time.Second, nil
	}
	return time.ParseDuration(value)
}

// cmdModel dumps the universe so tools/diff_model.py can compare it against Python's.
// Deliberately only the ported half: claiming a field that is not built yet would make
// the comparison green for the wrong reason.
func cmdModel(args []string) error {
	member, err := savedMember()
	if err != nil {
		return err
	}
	universe, err := model.BuildLive(member, loadState(member.LeagueID()), 2*time.Hour)
	if err != nil {
		return err
	}
	blob, err := json.MarshalIndent(map[string]any{"universe": universe}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(blob))
	if !contains(args, "--json") {
		fmt.Fprintf(os.Stderr, "  %d jugadores · %d anuncios · %d partidos · peticiones %+v\n",
			len(universe.Players), len(universe.Market), len(universe.Fixtures),
			httpx.Stats())
	}
	return nil
}

// loadState reads the standing instructions and the house rules; the stars come from the app, in
// BuildLive. A missing file is not an error: no instructions is a perfectly good state.
func loadState(leagueID string) model.State {
	state := model.State{Starred: map[string]bool{}, Raids: map[string]bool{},
		House:       rules.Open(config.Default()).For(leagueID),
		OwnUnlogged: spend.Open(config.Default()).Total(leagueID)}
	armed, err := policies.Open(config.Default()).Load()
	if err == nil {
		for id, policy := range armed {
			if policy.Raid {
				state.Raids[id] = true
			}
		}
	}
	return state
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// resolveLeague returns (league_id, team_id), remembering the choice in settings.json. A
// fresh install has nothing saved, so the ids are discovered from the account: the first
// league it belongs to, and our team inside it.
func resolveLeague(wanted string) (string, string, error) {
	settings := loadSettings()
	// The profile's league first: a league just switched to has no settings yet.
	leagueID := fallbackText(wanted, fallbackText(config.League, text(settings["league_id"])))
	teamID := text(settings["team_id"])
	if leagueID != "" && teamID != "" {
		return leagueID, teamID, nil
	}

	account := api.AccountOf(config.Default())
	entries, err := account.Leagues(time.Hour)
	if err != nil {
		return "", "", err
	}
	if len(entries) == 0 {
		return "", "", fmt.Errorf("la cuenta no esta en ninguna liga")
	}
	chosen := entries[0]
	// No league in the profile yet. The server asks on its page when there are several; the
	// command line, which nobody can ask, takes the first or the one named.
	if config.League == "" && config.Account != "" && askLeague && len(entries) > 1 && wanted == "" {
		return "", "", errChooseLeague
	}
	if config.League == "" && config.Account != "" {
		for _, entry := range entries {
			if leagueID != "" && text(entry["id"]) == leagueID {
				chosen = entry
			}
		}
		if err := config.SetActive(config.Account, text(chosen["id"])); err != nil {
			return "", "", err
		}
		config.Use(config.Account, text(chosen["id"]))
		leagueID = text(chosen["id"])
	}
	if leagueID != "" {
		for _, entry := range entries {
			if text(entry["id"]) == leagueID {
				chosen = entry
				break
			}
		}
	}
	leagueID = text(chosen["id"])
	if teamID, err = account.Team(leagueID); err != nil {
		return "", "", err
	}
	if err := saveSettings(map[string]any{"league_id": leagueID, "team_id": teamID,
		"league_name": chosen["name"]}); err != nil {
		return "", "", err
	}
	slog.Info("league resolved", "league", leagueID, "team", teamID)
	return leagueID, teamID, nil
}

// askLeague is set by serve: with several leagues and none chosen, the page asks instead of
// the first being taken.
var askLeague bool

var errChooseLeague = errors.New("la cuenta esta en varias ligas: elige una en la pagina")

func loadSettings() map[string]any {
	settings := map[string]any{}
	if raw, err := os.ReadFile(config.SettingsFile); err == nil {
		if json.Unmarshal(raw, &settings) != nil {
			return map[string]any{}
		}
	}
	return settings
}

func saveSettings(values map[string]any) error {
	if err := config.EnsureDirs(); err != nil {
		return err
	}
	merged := loadSettings()
	for key, value := range values {
		merged[key] = value
	}
	blob, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(config.SettingsFile, blob, 0o600)
}

func savedLeague() (string, string, error) {
	var settings struct {
		LeagueID string `json:"league_id"`
		TeamID   string `json:"team_id"`
	}
	raw, err := os.ReadFile(config.SettingsFile)
	if err != nil {
		return "", "", fmt.Errorf("no hay liga guardada: %w", err)
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", "", err
	}
	return settings.LeagueID, settings.TeamID, nil
}

func savedMember() (*api.Member, error) {
	leagueID, teamID, err := savedLeague()
	if err != nil {
		return nil, err
	}
	return api.AccountOf(config.Default()).Member(leagueID, teamID)
}

// cmdWake prints what the scheduler would decide for a recorded payload at a given
// instant. Both sides take `now` as an argument precisely so the decision is reproducible:
// a scheduler that can only be observed live cannot be compared.
func cmdWake(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("uso: wake <payload.json> <now RFC3339> [tick_s] [last_full] [watched]")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var wrapper struct {
		Universe schedule.Payload `json:"universe"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return err
	}
	payload := wrapper.Universe
	if len(payload.Players) == 0 {
		// Also accept a bare payload, which is what the server's /api/state returns.
		if err := json.Unmarshal(raw, &payload); err != nil {
			return err
		}
	}
	// Policies live in a file, not in the dump.
	state := loadState("")
	payload.Policies = map[string]schedule.Policy{}
	for id := range state.Raids {
		payload.Policies[id] = schedule.Policy{Raid: true}
	}

	now, err := time.Parse(time.RFC3339, args[1])
	if err != nil {
		return err
	}
	tick := 120 * time.Second
	if len(args) > 2 {
		seconds, err := strconv.Atoi(args[2])
		if err != nil {
			return err
		}
		tick = time.Duration(seconds) * time.Second
	}
	var lastFull time.Time
	if len(args) > 3 && args[3] != "-" {
		if lastFull, err = time.Parse(time.RFC3339, args[3]); err != nil {
			return err
		}
	}
	watched := len(args) > 4 && args[4] == "true"

	deadlines := schedule.Deadlines(payload, now, time.Time{})
	fmt.Printf("vencimientos: %d\n", len(deadlines))
	for index, deadline := range deadlines {
		if index >= 10 {
			break
		}
		fmt.Printf("  %+7.0fs  %s\n", deadline.At.Sub(now).Seconds(), deadline.Why)
	}
	fmt.Printf("en juego: %d (mios %d)\n",
		len(schedule.LiveMatches(payload, now, false)),
		len(schedule.LiveMatches(payload, now, true)))
	decision := schedule.NextWake(payload, now, tick, lastFull, watched, time.Time{})
	fmt.Printf("decision: +%.0fs %s %s\n", decision.At.Sub(now).Seconds(),
		decision.Kind, decision.Why)
	return nil
}

// cmdCalls prints the request each operation would build, with fixed arguments and
// without sending anything. It exists to be compared against Python's: the ids here are
// unobvious and hard-won, and a port that swaps two of them fails in the most expensive
// way there is.
// validationTable is shared with tools/diff_writes.py by construction: the same rows, in
// the same order, so the two answers can be lined up.
var validationTable = []struct {
	Label string
	Case  writes.ValidationCase
}{
	{"puja normal", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 1_000_000},
		writes.Player{Name: "X", MinBid: 900_000, IdealBid: 2_000_000}, 50_000_000)},
	{"puja por debajo del minimo", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 800_000},
		writes.Player{Name: "X", MinBid: 900_000, IdealBid: 2_000_000}, 50_000_000)},
	{"puja de cero", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 0},
		writes.Player{Name: "X"}, 50_000_000)},
	{"puja mayor que el saldo", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 2_000_000},
		writes.Player{Name: "X", IdealBid: 9_000_000}, 1_000_000)},
	{"puja sobre el techo rentable", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 3_000_000},
		writes.Player{Name: "X", IdealBid: 2_000_000}, 50_000_000)},
	{"puja sin rentabilidad conocida", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 1_000_000},
		writes.Player{Name: "X"}, 50_000_000)},
	{"puja que se come medio saldo", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 600_000},
		writes.Player{Name: "X", IdealBid: 900_000}, 1_000_000)},
	{"puja con rivales", validationCase("bid",
		writes.Args{MarketID: "M", Amount: 1_000_000},
		writes.Player{Name: "X", IdealBid: 2_000_000, Bids: 3}, 50_000_000)},
	{"clausula pagada de menos", validationCase("pay_clause",
		writes.Args{PlayerTeamID: "PT", Amount: 9_000_000},
		writes.Player{Name: "X", Clause: 10_000_000}, 50_000_000)},
	{"clausula exacta", validationCase("pay_clause",
		writes.Args{PlayerTeamID: "PT", Amount: 10_000_000},
		writes.Player{Name: "X", Clause: 10_000_000}, 50_000_000)},
	{"clausula sin saldo", validationCase("pay_clause",
		writes.Args{PlayerTeamID: "PT", Amount: 10_000_000},
		writes.Player{Name: "X", Clause: 10_000_000}, 5_000_000)},
	{"oferta directa negativa", validationCase("direct_offer",
		writes.Args{MarketID: "M", Amount: -1},
		writes.Player{Name: "X"}, 50_000_000)},
	{"aceptar por debajo del valor", validationCase("accept_offer",
		writes.Args{MarketID: "M", OfferID: "O", Amount: 8_000_000},
		writes.Player{Name: "X", Value: 10_000_000}, 0)},
	{"aceptar por encima del techo", validationCase("accept_offer",
		writes.Args{MarketID: "M", OfferID: "O", Amount: 12_000_000},
		writes.Player{Name: "X", Value: 10_000_000, IdealBid: 11_000_000}, 0)},
	{"retirar del mercado", validationCase("withdraw",
		writes.Args{MarketID: "M"},
		writes.Player{Name: "X"}, 50_000_000)},
}

func validationCase(name string, args writes.Args, player writes.Player,
	cash int64) writes.ValidationCase {
	return writes.ValidationCase{Name: name, Args: args, Player: player, Cash: cash}
}

// cmdPlan is what the standing instructions would do, and what the scheduled raids would do,
// from a recorded squad. Nothing is executed: this prints the plan.
func cmdPlan(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("uso: plan <players.json> [saldo]")
	}
	body, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var players []map[string]any
	if err := json.Unmarshal(body, &players); err != nil {
		return err
	}
	cash := 0.0
	if len(args) > 1 {
		if cash, err = strconv.ParseFloat(args[1], 64); err != nil {
			return err
		}
	}
	armed, err := policies.Open(config.Default()).Load()
	if err != nil {
		return err
	}
	blob, err := json.Marshal(map[string]any{
		"plan":  policies.Plan(players, armed, time.Now()),
		"raids": policies.RaidPlan(players, armed, cash, nil),
	})
	if err != nil {
		return err
	}
	fmt.Println(string(blob))
	return nil
}

// cmdAdvise runs the advice layer over a recorded universe, so the buckets can be compared
// bucket by bucket. Budget and debt are arguments: they come from the API in a live run and
// from the comparison in this one.
func cmdAdviseJSON(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("uso: advise-json <universe.json> <saldo> [deuda] [limite]")
	}
	body, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var universe map[string]any
	if err := json.Unmarshal(body, &universe); err != nil {
		return err
	}
	budget, err := strconv.ParseFloat(args[1], 64)
	if err != nil {
		return err
	}
	debt := 0.0
	if len(args) > 2 {
		if debt, err = strconv.ParseFloat(args[2], 64); err != nil {
			return err
		}
	}
	limit := 15
	if len(args) > 3 {
		if limit, err = strconv.Atoi(args[3]); err != nil {
			return err
		}
	}

	blob, err := json.Marshal(advice.Recommend(universe, budget, debt, limit))
	if err != nil {
		return err
	}
	fmt.Println(string(blob))
	return nil
}

// cmdMatch resolves players across the two sources from files, so the result can be
// compared: the matcher is a pure function of three lists.
func cmdMatch(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("uso: match <players.json> <ffmarket.json> <teams.json>")
	}
	load := func(path string) ([]map[string]any, error) {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var out []map[string]any
		return out, json.Unmarshal(body, &out)
	}
	players, err := load(args[0])
	if err != nil {
		return err
	}
	market, err := load(args[1])
	if err != nil {
		return err
	}
	teams, err := load(args[2])
	if err != nil {
		return err
	}

	matched, unmatched := matching.MatchMarket(players, market,
		matching.BuildTeamIndex(teams))

	// Only the ids: comparing the whole rows would compare the scraper again, which has its
	// own harness.
	pairs := make(map[string]string, len(matched))
	for id, row := range matched {
		pairs[id] = fmt.Sprint(row["ff_id"])
	}
	loose := make([]string, 0, len(unmatched))
	for _, row := range unmatched {
		loose = append(loose, fmt.Sprint(row["ff_id"]))
	}
	sort.Strings(loose)

	blob, err := json.Marshal(map[string]any{"matched": pairs, "unmatched": loose})
	if err != nil {
		return err
	}
	fmt.Println(string(blob))
	return nil
}

// cmdScrape parses one saved futbolfantasy page and prints the result as JSON. The page
// comes from a file rather than the network so both implementations can be handed the exact
// same bytes: these parsers read somebody else's HTML, which is the most fragile code here
// and the most worth comparing.
func cmdScrape(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("uso: scrape <mercado|detalle|jugador|ausencias> <fichero.html> [tipo]")
	}
	body, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	page := string(body)

	var out any
	switch args[0] {
	case "mercado":
		out = futbolfantasy.ParseMarket(page)
	case "equipos":
		out = futbolfantasy.ParseTeamMap(page)
	case "detalle":
		out = futbolfantasy.ParseDetail(page)
	case "jugador":
		out = futbolfantasy.ParsePlayerPage(page)
	case "ausencias":
		kind := "lesionado"
		if len(args) > 2 {
			kind = args[2]
		}
		out = futbolfantasy.ParseAbsences(page, kind)
	default:
		return fmt.Errorf("pagina desconocida: %s", args[0])
	}

	blob, err := json.Marshal(out)
	if err != nil {
		return err
	}
	fmt.Println(string(blob))
	return nil
}

// cmdReport is the page from Go's own model: its API client, its scrapers, its matcher, its
// advice layer, its renderer. Nothing calls Python.
func cmdReport(args []string) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	output := flags.String("output", "", "donde escribirla (por defecto, salida estandar)")
	generated := flags.String("generado", "", "marca de tiempo fija, para comparar")
	budget := flags.Float64("budget", 0, "saldo, si no se quiere leer de la API")
	if err := flags.Parse(args); err != nil {
		return err
	}

	member, err := savedMember()
	if err != nil {
		return err
	}
	universe, err := model.BuildLive(member, loadState(member.LeagueID()), 2*time.Hour)
	if err != nil {
		return err
	}
	if *budget != 0 {
		cashOverride = budget
	}

	// A file written by `report` acts on nothing, whatever the server would do.
	page, err := renderPage(universe, member, *generated, "informe")
	if err != nil {
		return err
	}
	if *output == "" {
		fmt.Print(page)
		return nil
	}
	return os.WriteFile(*output, []byte(page), 0o644)
}

// cashOverride lets `report --budget` skip reading /money, which the frozen comparison needs.
var cashOverride *float64

// detailFill is set by serve only: a page served is drawn at once and filled in as the
// futbolfantasy pages land, while everything else that draws one waits for them all.
var detailFill *advice.Filler

// renderPage is the whole document from a built universe: the advice layer, the per-player
// enrichment, the standing instructions and the renderer. Shared by `report` and the server,
// so the page cannot differ between them.
// RaidGrace is how long after a clause opens the payment is attempted, and how far ahead of one
// the cycle is willing to wait. Both are small on purpose: a clause raid is decided in the first
// second, and a cycle that sleeps longer than this is a cycle doing nothing useful.
const (
	RaidGrace = 300 * time.Millisecond
	RaidWait  = 15 * time.Second
)

// untilNextInstant is how long to wait for the next instant an instruction is waiting on, and
// what it is: a clause opening, which is a race; one of my own listings expiring, which is when a
// "siempre en mercado" player has to be listed again; the hour a shield or a raise was booked
// for; and, for a player on autoblindaje, his clause unlocking, his shield ending and the window
// reopening.
//
// Only instants about to happen count. Waiting for one that opens tomorrow would stop the loop.
func untilNextInstant(rows []map[string]any, armed map[string]policies.Policy,
	window schedule.Window) (time.Duration, string) {
	now := time.Now()
	wait, why := time.Duration(0), ""
	consider := func(stamp, reason string) {
		if stamp == "" {
			return
		}
		when, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			return
		}
		left := when.Sub(now) + RaidGrace
		if left <= 0 || left > RaidWait {
			return
		}
		if wait == 0 || left < wait {
			wait, why = left, reason
		}
	}

	for _, row := range rows {
		policy, ok := armed[text(row["id"])]
		if !ok {
			continue
		}
		if policy.Raid {
			consider(text(row["clause_locked_until"]),
				"se abre la clausula de "+text(row["name"]))
			consider(text(row["shielded_until"]), "acaba el blindaje de "+text(row["name"]))
		}
		if policy.AlwaysList {
			consider(text(mapFrom(row["market"])["expires"]),
				"vence el anuncio de "+text(row["name"]))
		}
		if policy.Shield && policy.ShieldAt != nil {
			consider(*policy.ShieldAt, "toca blindar a "+text(row["name"]))
		}
		consider(text(policy.RaiseAt), "toca subir la clausula de "+text(row["name"]))
		if policy.AutoShield && truthyValue(row["is_mine"]) {
			consider(text(row["clause_locked_until"]), "se abre la clausula de "+text(row["name"]))
			consider(text(row["shielded_until"]), "acaba el blindaje de "+text(row["name"]))
			consider(window.OpensAt, "reabre la ventana de clausulas")
		}
	}
	return wait, why
}

// endingRows is how my bids and offers ended, as the generic rows the page reads. Read at render
// time rather than kept in memory: it is a file precisely so that a restart does not lose it.
// orderRows is the log of what became of the standing instructions, in the same shape the page
// reads everything else in.
func orderRows() []map[string]any {
	saved := outcomes.Open(config.Default()).LoadOrders()
	if len(saved) == 0 {
		return nil
	}
	if len(saved) > 20 {
		saved = saved[:20]
	}
	blob, err := json.Marshal(saved)
	if err != nil {
		return nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(blob, &rows); err != nil {
		return nil
	}
	return rows
}

func dismissedKeys() map[string]bool {
	out := map[string]bool{}
	for key := range dismissed.Open(config.Default()).Load() {
		out[key] = true
	}
	return out
}

func endingRows() []map[string]any {
	saved := outcomes.Open(config.Default()).Load()
	if len(saved) == 0 {
		return nil
	}
	if len(saved) > 12 {
		saved = saved[:12]
	}
	blob, err := json.Marshal(saved)
	if err != nil {
		return nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(blob, &rows); err != nil {
		return nil
	}
	return rows
}

// automaticArgs addresses what the plan asks for the way the API expects it: a listing and a
// clause travel by squad slot, everything else by market and offer.
// clauseWindow is the clause window for a known calendar, and nothing when the calendar is
// missing: an unknown window must not stand a raid down.
func clauseWindow(fixtures []model.Fixture) *schedule.Window {
	if len(fixtures) == 0 {
		return nil
	}
	narrow := make([]schedule.Fixture, 0, len(fixtures))
	for _, fixture := range fixtures {
		narrow = append(narrow, schedule.Fixture{Week: fixture.Week, Kickoff: fixture.Kickoff})
	}
	window := schedule.Clauses(narrow, time.Now())
	return &window
}

// endRaise takes a booked raise down and writes how it ended: the game never knew it existed.
func endRaise(id, name string, amount float64, outcome, why string) {
	if err := policies.Open(config.Default()).Clear(id, "raise"); err != nil {
		slog.Warn("raise booking not cleared", "reason", err.Error())
	}
	recordRaise(id, name, amount, outcome, why)
}

func recordRaise(id, name string, amount float64, outcome, why string) {
	if err := outcomes.Open(config.Default()).AppendOrders(outcomes.Order{PlayerID: id,
		Player: name, Kind: "subida de clausula", Outcome: outcome, Amount: amount,
		Why: why}); err != nil {
		slog.Warn("instruction ending not saved", "reason", err.Error())
	}
}

func automaticArgs(action policies.Row) writes.Args {
	return writes.Args{
		Amount:       int64(number(action["amount"])),
		MarketID:     text(action["market_id"]),
		OfferID:      text(action["offer_id"]),
		PlayerID:     text(action["player_id"]),
		PlayerTeamID: text(action["player_team_id"]),
	}
}

// squadOf is what the member owns in a built world, for the guard to refuse acting on anybody else.
func squadOf(universe *model.Universe) *writes.Squad {
	if universe == nil {
		return nil
	}
	squad := &writes.Squad{Slots: map[string]bool{}, Listings: map[string]bool{}}
	for _, player := range universe.Players {
		if !player.IsMine {
			continue
		}
		if player.PlayerTeamID != nil {
			squad.Slots[*player.PlayerTeamID] = true
		}
		if player.MarketEntry != nil {
			squad.Listings[player.MarketEntry.MarketID] = true
		}
	}
	for _, listing := range universe.Market {
		if listing.IsMine {
			squad.Listings[listing.MarketID] = true
		}
	}
	return squad
}

// automaticPlayer is what the guard judges an unattended write against, built from the same
// squad row the manual path reads: without the hold fields the league rule applied to what a
// person did and not to what the standing instructions did.
func automaticPlayer(row map[string]any, exceptions string) writes.Player {
	return writes.Player{
		Name:           text(row["name"]),
		Value:          number(row["value"]),
		Available:      truthyValue(row["available"]),
		SaleLocked:     truthyValue(row["sale_locked"]),
		HoldUntil:      text(row["hold_until"]),
		HoldExceptions: exceptions,
		Clause:         int64(number(row["clause"])),
		Shielded:       truthyValue(row["shielded"]),
		ShieldedUntil:  text(row["shielded_until"]),
	}
}

// playerRows is the universe's players as the generic rows the policy engine reads.
func playerRows(universe *model.Universe) []map[string]any {
	blob, err := json.Marshal(universe.Players)
	if err != nil {
		return nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(blob, &rows); err != nil {
		return nil
	}
	return rows
}

// mineByWeek is how many of my players each team had, per matchday already played. The API has no
// history, so it comes from undoing the transfer log back to each kick-off: counting a fortnight
// old fixture with today's squad says "3 de los tuyos juegan" about players who were not there.
func mineByWeek(universe *model.Universe) map[int]map[string]int {
	if universe == nil || universe.MyTeamID == nil {
		return nil
	}
	userOfTeam := map[string]string{}
	for teamID, team := range universe.LeagueTeams {
		if team != nil && team.UserID != "" {
			userOfTeam[teamID] = team.UserID
		}
	}
	me := userOfTeam[*universe.MyTeamID]
	if me == "" {
		return nil
	}

	today := map[string]string{}
	teamOf := map[string]string{}
	for _, player := range universe.Players {
		teamOf[player.ID] = player.TeamID
		if player.OwnerTeamID == nil {
			continue
		}
		if user := userOfTeam[*player.OwnerTeamID]; user != "" {
			today[player.ID] = user
		}
	}

	// The first kick-off of each matchday is the instant its squads counted.
	kickoffs := map[int]time.Time{}
	for _, fixture := range universe.Schedule {
		when, err := time.Parse(time.RFC3339, fixture.Kickoff)
		if err != nil {
			continue
		}
		if seen, ok := kickoffs[fixture.Week]; !ok || when.Before(seen) {
			kickoffs[fixture.Week] = when
		}
	}

	now := time.Now()
	out := map[int]map[string]int{}
	for week, kickoff := range kickoffs {
		if !kickoff.Before(now) {
			continue // still to come: today's squad is the only truthful answer
		}
		counts := map[string]int{}
		for playerID, user := range model.OwnershipAt(universe.Activity, today, kickoff) {
			if user == me {
				counts[teamOf[playerID]]++
			}
		}
		out[week] = counts
	}
	return out
}

func renderPage(universe *model.Universe, member *api.Member, generated,
	mode string) (string, error) {
	document, err := buildDocument(universe, member, generated, mode)
	if err != nil {
		return "", err
	}
	return document.HTML(), nil
}

// prepareRender sets the render globals once; set on every render, two renders at once raced.
var prepareRender = sync.OnceFunc(func() {
	render.Build = buildVersion
	render.FFPages = futbolfantasy.StoredDetail
	var crests map[string]string
	if body, err := os.ReadFile(filepath.Join(config.CacheRoot, "crests.json")); err == nil {
		if json.Unmarshal(body, &crests) == nil {
			render.Crests = crests
		}
	}
})

func buildDocument(universe *model.Universe, member *api.Member, generated,
	mode string) (render.Document, error) {
	cash := 0.0
	if cashOverride != nil {
		cash = *cashOverride
	} else if money, err := member.Money(time.Minute); err == nil {
		cash = money.TeamMoney
	}
	server.Rendering.Reached("Saldo", 1, 1)

	// The advice layer and the page read the same generic rows, so the universe goes through
	// JSON once. One conversion, in one place, rather than two shapes of the world.
	blob, err := json.Marshal(universe)
	if err != nil {
		return render.Document{}, err
	}
	var generic map[string]any
	if err := json.Unmarshal(blob, &generic); err != nil {
		return render.Document{}, err
	}
	buckets := advice.Recommend(generic, cash, 0, 15)
	server.Rendering.Reached("Calculando consejos", 1, 1)
	// The per-player pages, once each: this is what fills the profitable ceiling the page
	// judges a price by. Served, the page is drawn with the ones in hand and the rest fill in
	// behind it; anywhere else it waits for all of them.
	if detailFill != nil {
		detailFill.Enrich(buckets, 15)
		server.Rendering.Reached("Fichas de futbolfantasy", 1, 1)
	} else {
		advice.EnrichBucketsReporting(buckets, 15, futbolfantasy.DetailTTL, func(done, total int) {
			server.Rendering.Reached("Fichas de futbolfantasy", done, total)
		})
	}

	armed, err := policies.Open(config.Default()).Load()
	if err != nil {
		return render.Document{}, err
	}
	players := rowsFrom(generic["players"])
	policyRows := map[string]map[string]any{}
	for id, policy := range armed {
		row := map[string]any{}
		if policy.MinPrice != nil {
			row["min_price"] = *policy.MinPrice
		}
		if policy.AcceptAbove != nil {
			row["accept_above"] = *policy.AcceptAbove
		}
		if policy.AutoSell {
			row["auto_sell"] = true
		}
		policyRows[id] = row
	}

	// The rules are per league, so they are read with the league the page belongs to.
	leagueID, _, _ := savedLeague()
	house := rules.Open(config.Default()).For(leagueID)

	stamp := generated
	if stamp == "" {
		stamp = time.Now().Format("02/01/2006 15:04")
	}
	league := ""
	if settings, err := os.ReadFile(config.SettingsFile); err == nil {
		var parsed struct {
			LeagueName string `json:"league_name"`
		}
		if json.Unmarshal(settings, &parsed) == nil {
			league = parsed.LeagueName
		}
	}

	assets := os.Getenv("FANTASY_ASSETS")
	if assets == "" {
		assets = "assets"
	}
	read := func(name string) string {
		body, err := os.ReadFile(filepath.Join(assets, name))
		if err != nil {
			return ""
		}
		return string(body)
	}
	prepareRender()

	raises := policies.RaisePlan(players, armed, cash, time.Now())
	document := render.Document{
		Universe: generic, Advice: buckets, Generated: stamp, LeagueName: league,
		MineByWeek: mineByWeek(universe), Mode: mode, Endings: endingRows(),
		Orders: orderRows(), Dismissed: dismissedKeys(),
		// The plan reads the same buckets the tables do, so what it proposes and what they
		// list can never disagree.
		Swaps:          advice.ReadySwaps(generic, buckets, cash),
		HoldDays:       house.HoldDays,
		HoldExceptions: house.HoldExceptions,
		MaxDebtPct:     house.MaxDebtPct,
		RuleNotes:      house.Notes,
		CSS:            read("report.css"),
		Plan:           policies.Plan(players, armed, time.Now()),
		Raids: policies.RaidPlan(players, armed, cash-policies.Spent(raises),
			clauseWindow(universe.Schedule)),
		Raises: raises,
		Window: clauseWindow(universe.Schedule),
		// Spendable now: what my live bids hold is not there to spend twice.
		Money:    advice.Money(generic, cash-number(buckets["committed"]), time.Now()),
		Raise:    advice.ClausePlan(generic, cash-number(buckets["committed"])),
		Policies: policyRows,
	}
	server.Rendering.Reached("Plan y cláusulas", 1, 1)
	necro := necroporra.Open(config.Default()).Load()
	necroState := necroporra.FetchState(necro, config.Default().Scope(config.LevelMember))
	server.Rendering.Reached("Necroporra", 1, 1)
	document.NecroGameweek = necroState.Gameweek
	document.NecroDeadline = necroState.Deadline
	document.NecroClosesAt = necroState.ClosesAt
	document.NecroChosen = necroState.Chosen
	document.NecroOpen = necroState.Open
	document.NecroLastRound = necroState.LastRound
	document.NecroLastPicks = necroState.LastPicks
	document.NecroBallots = necroState.Ballots
	document.NecroProblem = necroState.Problem
	document.NecroShields = necroState.Shields
	document.NecroRoster = necro.Roster
	document.NecroCanVote = necro.CanVote()
	document.NecroPreview = os.Getenv("FANTASY_NECRO_PREVIEW") != ""
	return document, nil
}

// autoNecroVote is the side game's standing instruction: while the round's last two hours run
// and no vote has been cast, send the two weakest predicted teams. It checks every few minutes,
// casts at most once per gameweek, and does nothing until the window opens.
func autoNecroVote(cfg necroporra.Config, universe func() *model.Universe,
	myTeamID func() string) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	done := map[int]bool{}
	attempt := func() {
		// Without our own team the prediction cannot leave it out, and could vote for us.
		team := myTeamID()
		if team == "" {
			return
		}
		state := necroporra.FetchState(cfg, config.Default().Scope(config.LevelMember))
		if !state.Open || state.Voted() || done[state.Gameweek] || state.ClosesAt.IsZero() {
			return
		}
		if left := time.Until(state.ClosesAt); left <= 0 || left > 2*time.Hour {
			return
		}
		uni := universe()
		if uni == nil {
			return
		}
		blob, err := json.Marshal(uni)
		if err != nil {
			return
		}
		var generic map[string]any
		if json.Unmarshal(blob, &generic) != nil {
			return
		}
		picks := necroporra.Picks(necroporra.Predict(generic, cfg.Roster, team))
		if len(picks) != 2 {
			return
		}
		loggedOut, err := necroporra.CastVote(cfg, state.Gameweek, picks[0].NecroID, picks[1].NecroID)
		if err != nil {
			slog.Warn("necroporra auto-vote failed", "logged_out", loggedOut, "reason", err.Error())
			return
		}
		done[state.Gameweek] = true
		slog.Info("necroporra auto-vote cast", "gameweek", state.Gameweek,
			"picks", picks[0].Name+", "+picks[1].Name)
	}
	attempt()
	for range ticker.C {
		attempt()
	}
}

// cmdPage renders the whole document from a dump, so it can be compared with Python's
// byte for byte. The timestamp and the league name are arguments because a page that reads
// the clock cannot be compared with anything.
func cmdPage(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("uso: page <dump.json> <generado> [liga]")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var blob struct {
		Universe map[string]any `json:"universe"`
		Advice   map[string]any `json:"advice"`
	}
	if err := json.Unmarshal(raw, &blob); err != nil {
		return err
	}
	league := ""
	if len(args) > 2 {
		league = args[2]
	}

	assets := os.Getenv("FANTASY_ASSETS")
	if assets == "" {
		assets = "assets"
	}
	read := func(name string) string {
		body, err := os.ReadFile(filepath.Join(assets, name))
		if err != nil {
			return ""
		}
		return string(body)
	}

	// The crests come from the same cache file Python fills, so the page carries the same
	// badges rather than a second download.
	var crests map[string]string
	if body, err := os.ReadFile(filepath.Join(config.CacheRoot, "crests.json")); err == nil {
		_ = json.Unmarshal(body, &crests)
		render.Crests = crests
	}

	// The two standing-instruction tables come precomputed in the dump when it has them:
	// their rows are the policy engine's output, not the model's.
	document := render.Document{
		Universe: blob.Universe, Advice: blob.Advice,
		Swaps:     advice.Swaps(blob.Universe, blob.Advice, number(blob.Advice["budget"])),
		Generated: args[1], LeagueName: league,
		CSS:  read("report.css"),
		Plan: rowsFrom(blob.Advice["_plan"]), Raids: rowsFrom(blob.Advice["_raids"]),
		Policies: policiesFrom(blob.Advice["_policies"]),
	}
	fmt.Print(document.HTML())
	return nil
}

// rowsFrom takes rows in either shape: []any when they were parsed from JSON, and
// []map[string]any when they came straight from the advice layer. Handling only the first is
// how every bucket in the CLI came back empty while the model was perfectly fine.
func rowsFrom(value any) []map[string]any {
	if already, ok := value.([]map[string]any); ok {
		return already
	}
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if row, ok := item.(map[string]any); ok {
			out = append(out, row)
		}
	}
	return out
}

func policiesFrom(value any) map[string]map[string]any {
	asMap, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]map[string]any, len(asMap))
	for key, item := range asMap {
		if row, ok := item.(map[string]any); ok {
			out[key] = row
		}
	}
	return out
}

func cmdChecks() error {
	for _, row := range validationTable {
		refused, _, warnings := writes.Validate(row.Case)
		fmt.Printf("%-32s %-8s %d\n", row.Label, boolWord(refused), len(warnings))
	}
	return nil
}

func boolWord(value bool) string {
	if value {
		return "rechaza"
	}
	return "acepta"
}

func cmdCalls() error {
	fixed := writes.Args{
		MarketID: "M", BidID: "B", OfferID: "O", PlayerID: "P", PlayerTeamID: "PT", Amount: 1000,
		Goalkeeper: "G", Defender: []string{"D"}, Midfield: []string{"M"},
		Striker: []string{"S"}, Formation: []int{3, 4, 3},
	}
	names := make([]string, 0, len(writes.Operations))
	for name := range writes.Operations {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		call, err := writes.Shape(name, fixed)
		if err != nil {
			return err
		}
		body := ""
		if call.Body != nil {
			blob, err := json.Marshal(call.Body)
			if err != nil {
				return err
			}
			body = string(blob)
		}
		fmt.Printf("%-15s %-6s %s\n", name, call.Method, call.Path)
		if body != "" {
			fmt.Printf("%16s%s\n", "", body)
		}
	}
	return nil
}

func cmdPaths() error {
	fmt.Printf("  config %s\n  state  %s\n  cache  %s\n",
		config.ConfigDir, config.StateDir, config.CacheDir)
	return nil
}

func cmdAuth(args []string) error {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "browser":
		pending, err := auth.StartLogin()
		if err != nil {
			return err
		}
		fmt.Println("Abre esto, entra, y cuando el navegador falle al ir a")
		fmt.Println("authredirect:// copia la direccion completa de la barra:")
		fmt.Println()
		fmt.Println(pending.URL)
		fmt.Println()
		fmt.Println(cli.Dim("  Luego: fantasy auth code '<la direccion>'"))
		fmt.Println(cli.Dim("  Caduca en 15 minutos."))
		return nil

	case "code":
		if len(args) < 2 {
			return fmt.Errorf("uso: auth code '<url de redireccion>'")
		}
		pending, err := auth.LoadPending()
		if err != nil {
			return fmt.Errorf("no hay login empezado: ejecuta `auth browser` primero")
		}
		code, err := auth.ExtractCode(strings.Join(args[1:], " "), pending.State)
		if err != nil {
			return err
		}
		tokens, err := auth.ExchangeCode(code, pending.Verifier)
		if err != nil {
			return err
		}
		fmt.Println(cli.Green(fmt.Sprintf("Sesion guardada para %s",
			fallbackText(tokens.Email, "tu cuenta"))))
		return nil

	case "export":
		tokens, err := auth.For(config.Default().Account).Load()
		if err != nil {
			return err
		}
		if tokens == nil {
			return fmt.Errorf("sin sesion: ejecuta `fantasy auth browser`")
		}
		blob, err := json.MarshalIndent(tokens, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(blob))
		return nil

	case "status":
	default:
		return fmt.Errorf("no se que es `auth %s`: usa browser, code, status o export", action)
	}

	tokens, err := auth.For(config.Default().Account).Load()
	if err != nil {
		return err
	}
	if tokens == nil {
		fmt.Println("Sin sesion. Ejecuta: fantasy auth browser")
		fmt.Println(cli.Dim("  O abre la pagina: si no hay sesion, la pide ella misma."))
		return nil
	}
	left := tokens.SecondsLeft()
	state := fmt.Sprintf("valida (%d min)", left/60)
	if left <= 0 {
		state = "caducada"
	}
	fmt.Printf("Cuenta      : %s\n", tokens.Email)
	fmt.Printf("Proveedor   : %s\n", tokens.IDP)
	fmt.Printf("Token       : %s\n", state)
	fmt.Printf("Refresh     : %s\n", yesNo(tokens.RefreshToken != ""))
	fmt.Printf("client_id   : %s\n", tokens.ClientID)
	return nil
}

func yesNo(value bool) string {
	if value {
		return "si"
	}
	return "no"
}

func cmdCache() error {
	profile := config.Default()
	for _, level := range []config.Level{config.LevelGlobal, config.LevelLeague, config.LevelAccount,
		config.LevelMember} {
		dir := profile.Scope(level).Dir()
		entries, err := filepath.Glob(filepath.Join(dir, "*.cache"))
		if err != nil {
			return err
		}
		var total int64
		for _, path := range entries {
			if info, err := os.Stat(path); err == nil {
				total += info.Size()
			}
		}
		// Megabytes as Python prints them: 10^6, not 2^20. The figure is for a human, and
		// the two sides have to agree on it or every comparison starts with a false alarm.
		fmt.Printf("%d ficheros · %.1f MB en %s\n", len(entries), float64(total)/1_000_000, dir)
	}
	return nil
}

// cmdProbe is step 3 of the port made visible: the two cheap requests that answer
// whether anything moved, and the digest they produce. The digest has to equal the
// Python one for the same league state, byte for byte.
func cmdProbe(args []string) error {
	leagueID := ""
	if len(args) > 0 {
		leagueID = args[0]
	}
	if leagueID == "" {
		var settings struct {
			LeagueID string `json:"league_id"`
		}
		raw, err := os.ReadFile(config.SettingsFile)
		if err != nil {
			return fmt.Errorf("no hay liga guardada y no me has dado una: %w", err)
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			return err
		}
		leagueID = settings.LeagueID
	}

	account := api.AccountOf(config.Default())
	teamID, err := account.Team(leagueID)
	if err != nil {
		return err
	}
	member, err := account.Member(leagueID, teamID)
	if err != nil {
		return err
	}
	events, err := member.League().ActivityRaw(0, 0, true)
	if err != nil {
		return err
	}
	listings, err := member.Market(0, true)
	if err != nil {
		return err
	}

	rawListings := make([]map[string]any, 0, len(listings))
	for _, listing := range listings {
		blob, _ := json.Marshal(listing)
		var row map[string]any
		_ = json.Unmarshal(blob, &row)
		rawListings = append(rawListings, row)
	}
	parts := schedule.ProbeParts(events, rawListings)
	fmt.Printf("liga %s · %d eventos · %d anuncios\n", leagueID, len(events), len(listings))
	fmt.Printf("  events %s\n  market %s\n", parts["events"], parts["market"])
	fmt.Printf("  peticiones: %+v\n", httpx.Stats())
	return nil
}

// restart runs the binary again in place, on the profile active.json now names. Every path
// points at the active profile, so a switch is a fresh start rather than a swap under readers.
func restart() {
	self, err := os.Executable()
	if err == nil {
		slog.Info("restarting on the active profile", "account", config.Account)
		err = syscall.Exec(self, os.Args, os.Environ())
	}
	// Exec failed: exit, and the container's restart policy starts it on the new profile.
	slog.Error("could not restart in place", "reason", err.Error())
	os.Exit(1)
}

// listLeagues is every league the active account plays in.
func listLeagues(account *api.Account) ([]server.LeagueChoice, error) {
	entries, err := account.Leagues(time.Hour)
	if err != nil {
		return nil, err
	}
	out := []server.LeagueChoice{}
	for _, entry := range entries {
		out = append(out, server.LeagueChoice{ID: text(entry["id"]), Name: text(entry["name"])})
	}
	return out, nil
}
