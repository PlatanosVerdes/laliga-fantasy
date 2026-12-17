package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/advice"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/cli"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/eleven"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/futbolfantasy"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/matching"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/rewards"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/rules"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/usage"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/writes"
)

// world is the pair every reporting command needs: the universe and the advice over it. Built
// once here so no command has to remember the order of the steps.
type world struct {
	Universe *model.Universe
	Generic  map[string]any
	Advice   map[string]any
	Players  []map[string]any
	Cash     float64
	League   string
	TeamID   string
	Member   *api.Member
}

func loadWorld(limit int, enrich bool) (*world, error) {
	member, err := savedMember()
	if err != nil {
		return nil, err
	}
	universe, err := model.BuildLive(member, loadState(member.LeagueID()), 2*time.Hour)
	if err != nil {
		return nil, err
	}

	cash := 0.0
	if cashOverride != nil {
		cash = *cashOverride
	} else if money, err := member.Money(time.Minute); err == nil {
		cash = money.TeamMoney
	}

	blob, err := json.Marshal(universe)
	if err != nil {
		return nil, err
	}
	var generic map[string]any
	if err := json.Unmarshal(blob, &generic); err != nil {
		return nil, err
	}
	buckets := advice.Recommend(generic, cash, 0, limit)
	if enrich {
		advice.EnrichBuckets(buckets, limit, futbolfantasy.DetailTTL)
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
	return &world{Universe: universe, Generic: generic, Advice: buckets,
		Players: rowsFrom(generic["players"]), Cash: cash, League: league,
		TeamID: member.TeamID(), Member: member}, nil
}

func bucket(buckets map[string]any, name string) []map[string]any {
	return rowsFrom(buckets[name])
}

// --- squad ------------------------------------------------------------------------------

func cmdSquad(args []string) error {
	flags := flag.NewFlagSet("squad", flag.ContinueOnError)
	if err := flags.Parse(args); err != nil {
		return err
	}
	state, err := loadWorld(15, true)
	if err != nil {
		return err
	}
	squad := bucket(state.Advice, "squad")
	if len(squad) == 0 {
		fmt.Println(cli.Red("Necesito sesion y liga para ver tu plantilla."))
		return nil
	}

	cli.Heading("Mi plantilla")
	headers, rows, right := cli.PlayerRows(squad, "", nil)
	fmt.Println(cli.Table(headers, rows, right))

	total, xpts := 0.0, make([]float64, 0, len(squad))
	for _, player := range squad {
		total += number(player["value"])
		xpts = append(xpts, number(player["xpts"]))
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(xpts)))
	best := 0.0
	for index, value := range xpts {
		if index >= 11 {
			break
		}
		best += value
	}
	fmt.Println()
	fmt.Printf("  Valor total : %s\n", cli.Money(total))
	fmt.Printf("  xPts mejores 11: %.1f\n", best)
	return nil
}

// --- market -----------------------------------------------------------------------------

func cmdMarket(args []string) error {
	flags := flag.NewFlagSet("market", flag.ContinueOnError)
	position := flags.String("position", "", "filtrar por posicion (POR, DEF, MED, DEL)")
	maxPrice := flags.Float64("max-price", 0, "precio maximo")
	free := flags.Bool("free", false, "solo los que no tienen dueño")
	limit := flags.Int("limit", 25, "filas")
	if err := flags.Parse(args); err != nil {
		return err
	}
	state, err := loadWorld(15, false)
	if err != nil {
		return err
	}

	var players []map[string]any
	for _, player := range state.Players {
		if !truthyValue(player["available"]) {
			continue
		}
		if *position != "" && !strings.EqualFold(text(player["position"]), *position) {
			continue
		}
		if *maxPrice != 0 && number(player["value"]) > *maxPrice {
			continue
		}
		if *free && text(player["owner"]) != "" {
			continue
		}
		players = append(players, player)
	}
	sort.SliceStable(players, func(i, j int) bool {
		return number(players[i]["score"]) > number(players[j]["score"])
	})
	if len(players) > *limit {
		players = players[:*limit]
	}

	cli.Heading("Ranking por score")
	owner := &cli.Column{Header: "Dueño", Read: func(row map[string]any) string {
		if name := text(row["owner"]); name != "" {
			return name
		}
		return "libre"
	}}
	headers, rows, right := cli.PlayerRows(players, "", owner)
	fmt.Println(cli.Table(headers, rows, right))
	return nil
}

// --- advise -----------------------------------------------------------------------------

func cmdAdvise(args []string) error {
	flags := flag.NewFlagSet("advise", flag.ContinueOnError)
	limit := flags.Int("limit", 10, "filas por bloque")
	if err := flags.Parse(args); err != nil {
		return err
	}
	state, err := loadWorld(*limit, true)
	if err != nil {
		return err
	}

	fmt.Printf("\n  Saldo: %s · poder de compra: %s\n", cli.Money(state.Cash),
		cli.Money(state.Advice["spending_power"]))

	blocks := []struct {
		Title string
		Name  string
		Cost  string
	}{
		{"Pujar ahora · mercado libre", "bids_now", "entry_cost"},
		{"En venta por rivales", "asks", "entry_cost"},
		{"Cláusulas pagables", "raids", "entry_cost"},
		{"Candidatos a vender", "sells", ""},
	}
	for _, block := range blocks {
		rows := bucket(state.Advice, block.Name)
		cli.Heading(block.Title)
		if block.Name == "sells" {
			sort.SliceStable(rows, func(i, j int) bool {
				return !truthyValue(rows[i]["sale_locked"]) && truthyValue(rows[j]["sale_locked"])
			})
			reasons := &cli.Column{Header: "Motivos", Read: func(row map[string]any) string {
				items, _ := row["reasons"].([]any)
				out := make([]string, 0, len(items)+1)
				if lock := holdNote(row); lock != "" {
					out = append(out, lock)
				}
				for _, item := range items {
					out = append(out, fmt.Sprint(item))
				}
				if len(out) == 0 {
					return "-"
				}
				return strings.Join(out, "; ")
			}}
			headers, table, right := cli.PlayerRows(rows, "", reasons)
			fmt.Println(cli.Table(headers, table, right))
			continue
		}
		headers, table, right := cli.PlayerRows(rows, block.Cost, nil)
		fmt.Println(cli.Table(headers, table, right))
	}

	offers := bucket(state.Advice, "offers")
	if len(offers) > 0 {
		cli.Heading("Ofertas que has recibido")
		rows := make([][]string, 0, len(offers))
		for _, offer := range offers {
			verdict := "-"
			if lock := holdNote(offer); lock != "" {
				verdict = lock
			} else if truthyValue(offer["worth_taking"]) {
				verdict = cli.Green("merece la pena")
			}
			rows = append(rows, []string{
				text(offer["name"]), cli.Money(offer["value"]), cli.Money(offer["ask"]),
				cli.Money(offer["offer_amount"]),
				fmt.Sprintf("%.2fx", number(offer["vs_value"])), verdict,
			})
		}
		fmt.Println(cli.Table([]string{"jugador", "valor", "pides", "te ofrecen", "sobre valor",
			""}, rows, map[int]bool{1: true, 2: true, 3: true, 4: true}))
	}
	return nil
}

// holdNote says when the league's hold rule lets him be sold, empty when it already does.
func holdNote(row map[string]any) string {
	if !truthyValue(row["sale_locked"]) {
		return ""
	}
	if until := shortStamp(text(row["hold_until"])); until != "" {
		return "no se puede vender hasta " + until
	}
	return "no se puede vender todavia"
}

func shortStamp(stamp string) string {
	when, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	return when.Local().Format("02/01 15:04")
}

// --- standings and rivals ---------------------------------------------------------------

func cmdStandings(args []string) error {
	state, err := loadWorld(15, false)
	if err != nil {
		return err
	}
	rivals := bucket(state.Advice, "rivals")
	cli.Heading("Poder de compra de la liga")
	rows := make([][]string, 0, len(rivals))
	for _, team := range rivals {
		name := text(team["manager"])
		if name == "" {
			name = text(team["name"])
		}
		if truthyValue(team["is_me"]) {
			name = cli.Cyan(name + " (tú)")
		}
		rows = append(rows, []string{
			fmt.Sprintf("%d", int(number(team["cash_position"]))), name,
			fmt.Sprintf("%d", int(number(team["points"]))),
			cli.Money(team["squad_value"]), cli.Money(team["net_flow"]),
			cli.Money(team["estimated_cash"]), text(team["power"]),
		})
	}
	fmt.Println(cli.Table([]string{"#", "manager", "puntos", "plantilla", "neto", "caja",
		"poder"}, rows, map[int]bool{0: true, 2: true, 3: true, 4: true, 5: true}))

	model := mapFrom(state.Advice["cash_model"])
	fmt.Println()
	if truthyValue(model["anchored"]) {
		fmt.Printf("  %s\n", cli.Dim(fmt.Sprintf(
			"Caja reconstruida del historial sobre una base medida en tu propio saldo (%s). "+
				"El error que queda es la diferencia de recompensas diarias, como maximo %s.",
			cli.Money(model["base"]), cli.Money(model["uncertainty"]))))
	} else {
		fmt.Printf("  %s\n", cli.Dim("Sin saldo propio que leer: base asumida para todos."))
	}
	return nil
}

// --- activity ---------------------------------------------------------------------------

func cmdActivity(args []string) error {
	flags := flag.NewFlagSet("activity", flag.ContinueOnError)
	limit := flags.Int("limit", 25, "eventos")
	if err := flags.Parse(args); err != nil {
		return err
	}
	state, err := loadWorld(15, false)
	if err != nil {
		return err
	}

	cli.Heading("Movimientos de la liga")
	rows := [][]string{}
	for _, event := range state.Universe.Activity {
		if strings.Contains(event.Kind, "alinea") {
			continue
		}
		if len(rows) >= *limit {
			break
		}
		player, buyer, seller := "-", "-", "-"
		if event.Player != nil {
			player = *event.Player
		}
		if event.Buyer != nil {
			buyer = *event.Buyer
		}
		if event.Seller != nil {
			seller = *event.Seller
		}
		amount := "-"
		if event.Amount != nil {
			amount = cli.Money(*event.Amount)
		}
		// The value on the trade date is what says whether it was a steal.
		premium := "-"
		if event.Premium != nil {
			premium = fmt.Sprintf("%.2fx", *event.Premium)
		}
		// The T is a machine's separator: a person reads a space.
		rows = append(rows, []string{strings.Replace(event.Date, "T", " ", 1), event.Kind,
			player, seller, buyer, amount, premium})
	}
	fmt.Println(cli.Table([]string{"fecha", "tipo", "jugador", "vende", "compra", "importe",
		"sobre valor"}, rows, map[int]bool{5: true, 6: true}))
	return nil
}

// --- player -----------------------------------------------------------------------------

func cmdPlayer(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("uso: player <nombre>")
	}
	query := matching.Normalize(strings.Join(args, " "))
	state, err := loadWorld(15, true)
	if err != nil {
		return err
	}

	var found map[string]any
	for _, player := range state.Players {
		if strings.Contains(matching.Normalize(text(player["name"])), query) ||
			strings.Contains(matching.Normalize(text(player["full_name"])), query) {
			found = player
			break
		}
	}
	if found == nil {
		fmt.Println(cli.Red(fmt.Sprintf("no encuentro a nadie que se llame como '%s'",
			strings.Join(args, " "))))
		return nil
	}

	cli.Heading(fmt.Sprintf("%s · %s · %s", text(found["name"]), text(found["position"]),
		text(found["team"])))
	owner := text(found["owner"])
	if owner == "" {
		owner = "libre"
	}
	lines := [][2]string{
		{"Valor de mercado", cli.Money(found["value"])},
		{"Estado", text(found["status"])},
		{"Puntos 25/26", fmt.Sprintf("%.0f", number(found["last_season_points"]))},
		{"Puntos temporada", fmt.Sprintf("%.0f (media %.2f)", number(found["season_points"]),
			number(found["season_avg"]))},
		{"xPts / jornada", fmt.Sprintf("%.2f", number(found["xpts"]))},
		{"Puntos por millon", fmt.Sprintf("%.3f", number(found["points_value"]))},
		{"Score / ranking", fmt.Sprintf("%+.2f · #%d global · #%d en %s",
			number(found["score"]), int(number(found["rank"])),
			int(number(found["position_rank"])), text(found["position"]))},
		{"Dueño", owner},
	}
	if probability, ok := asFloatValue(found["start_probability"]); ok {
		lines = append(lines, [2]string{"Probabilidad titular", fmt.Sprintf("%.0f%%", probability)})
	}
	// The hierarchy is only on the player's own page, so it costs a request: one, cached, and only
	// for the player asked about.
	if name := fallbackText(text(found["ff_name"]), text(found["name"])); name != "" {
		page, err := futbolfantasy.PlayerPageFor(matching.SlugifyFF(name), text(found["ff_id"]),
			futbolfantasy.DetailTTL)
		if err != nil {
			slog.Debug("sin ficha de futbolfantasy", "player", name, "reason", err.Error())
		} else if rank := text(page["hierarchy"]); rank != "" {
			lines = append(lines, [2]string{"Jerarquia en su equipo", rank})
			if _, ok := asFloatValue(found["start_probability"]); !ok {
				if chance, ok := asFloatValue(page["start_probability"]); ok {
					lines = append(lines, [2]string{"Probabilidad titular",
						fmt.Sprintf("%.0f%% (de su ficha)", chance)})
				}
			}
		}
	}
	if clause := number(found["clause"]); clause != 0 {
		state := "abierta"
		if truthyValue(found["clause_locked"]) {
			state = "bloqueada"
		}
		if truthyValue(found["shielded"]) {
			state = "blindada"
			if until := shortStamp(text(found["shielded_until"])); until != "" {
				state += " hasta " + until
			}
		}
		lines = append(lines, [2]string{"Clausula",
			fmt.Sprintf("%s (%s)", cli.Money(clause), state)})
	}
	if absence := mapFrom(found["absence"]); absence != nil {
		lines = append(lines, [2]string{"Baja",
			fmt.Sprintf("%s · %s", text(absence["kind"]), text(absence["reason"]))})
	}
	for _, line := range lines {
		fmt.Printf("  %-22s %s\n", line[0], line[1])
	}
	return nil
}

// cmdUsage prints what the usage package recorded.
func cmdUsage(args []string) error {
	flags := flag.NewFlagSet("usage", flag.ContinueOnError)
	days := flags.Int("days", 7, "cuantos dias mirar")
	top := flags.Int("top", 12, "cuantas filas por tabla")
	if err := flags.Parse(args); err != nil {
		return err
	}
	since := time.Now().AddDate(0, 0, -*days)
	events, err := usage.Read(since)
	if err != nil {
		return err
	}
	summary := usage.Of(events)
	cli.Heading("Uso de la pagina")
	if summary.Events == 0 {
		fmt.Printf("  Sin eventos en los ultimos %d dias. Se recogen solo con `serve`, "+
			"y el fichero es %s\n", *days, config.UsageFile)
		return nil
	}
	fmt.Printf("  %d eventos · del %s al %s · %d desde el movil\n\n", summary.Events,
		summary.From.Local().Format("02/01"), summary.To.Local().Format("02/01 15:04"),
		summary.Phone)

	table := func(title string, rows []usage.Count, withTime bool) {
		if len(rows) == 0 {
			return
		}
		if len(rows) > *top {
			rows = rows[:*top]
		}
		out := make([][]string, 0, len(rows))
		for _, row := range rows {
			line := []string{tabName(row.Name), fmt.Sprintf("%d", row.Times)}
			if withTime {
				line = append(line, usage.Duration(row.Seconds))
			}
			out = append(out, line)
		}
		head := []string{title, "veces"}
		right := map[int]bool{1: true}
		if withTime {
			head = append(head, "tiempo")
			right[2] = true
		}
		fmt.Println(cli.Table(head, out, right))
		fmt.Println()
	}
	table("pestaña", summary.Tabs, true)
	table("clic", summary.Clicks, false)
	table("orden", summary.Sorts, false)
	printBehaviour(usage.Behave(events), *top)
	return nil
}

// tabNames are the tabs whose id is older than their label.
var tabNames = map[string]string{"rivales": "equipos", "ranking": "jugadores"}

func tabName(id string) string {
	if name, ok := tabNames[id]; ok {
		return name
	}
	return id
}

// printBehaviour is where the visits stumble, each table only when there is something in it.
func printBehaviour(b usage.Behaviour, top int) {
	cut := func(rows [][]string) [][]string {
		if len(rows) > top {
			return rows[:top]
		}
		return rows
	}
	show := func(title string, head []string, rows [][]string, right map[int]bool) {
		if len(rows) == 0 {
			return
		}
		cli.Heading(title)
		fmt.Println(cli.Table(head, cut(rows), right))
		fmt.Println()
	}
	renamed := func(text string) string {
		for id, name := range tabNames {
			text = strings.ReplaceAll(text, id, name)
		}
		return text
	}
	counts := func(rows []usage.Count) [][]string {
		out := [][]string{}
		for _, row := range rows {
			out = append(out, []string{renamed(row.Name), fmt.Sprintf("%d", row.Times)})
		}
		return out
	}
	fmt.Printf("  %d visitas\n\n", b.Sessions)

	tabs := [][]string{}
	for _, tab := range b.Tabs {
		tabs = append(tabs, []string{tabName(tab.Name), fmt.Sprintf("%d", tab.Visits),
			usage.Duration(tab.Seconds), usage.Duration(tab.Median),
			fmt.Sprintf("%.0f %%", 100*float64(tab.Bounces)/float64(max(1, tab.Visits)))})
	}
	show("Pestañas: rebote es irse en menos de 3 s",
		[]string{"pestaña", "visitas", "tiempo", "mediana", "rebote"}, tabs,
		map[int]bool{1: true, 2: true, 3: true, 4: true})
	show("Pasos rápidos: una pestaña de paso hacia otra", []string{"de → a", "veces"},
		counts(b.Hops), map[int]bool{1: true})
	show("Idas y vueltas: la del medio, menos de 10 s", []string{"ida y vuelta", "veces"},
		counts(b.RoundTrips), map[int]bool{1: true})
	show("Atrás con el navegador", []string{"de → a", "veces"}, counts(b.Backs),
		map[int]bool{1: true})

	dialogs := [][]string{}
	for _, d := range b.Dialogs {
		dialogs = append(dialogs, []string{d.Name, fmt.Sprintf("%d", d.Opened),
			fmt.Sprintf("%d", d.Confirmed), fmt.Sprintf("%d", d.Cancelled)})
	}
	show("Diálogos", []string{"operación", "abiertos", "confirmados", "cancelados"}, dialogs,
		map[int]bool{1: true, 2: true, 3: true})

	drawers := [][]string{}
	for _, d := range b.Drawers {
		drawers = append(drawers, []string{d.Name, fmt.Sprintf("%d", d.Times),
			usage.Duration(d.Median), fmt.Sprintf("%d", d.Quick)})
	}
	show("Fichas y paneles: cerrados en menos de 3 s", []string{"panel", "veces", "mediana", "al momento"},
		drawers, map[int]bool{1: true, 2: true, 3: true})
	show("Clics en algo que no es un botón", []string{"dónde · qué", "veces"}, counts(b.Dead),
		map[int]bool{1: true})
}

// --- daily reward -----------------------------------------------------------------------

// cmdReward reads what the reward is worth and whether today's is still there, and claims it
// when asked. The advert the app makes you watch is a flag in the body: the API attaches no
// proof to it.
func cmdReward(args []string) error {
	flags := flag.NewFlagSet("reward", flag.ContinueOnError)
	claim := flags.Bool("claim", false, "cobrarla ahora")
	if err := flags.Parse(args); err != nil {
		return err
	}
	member, err := savedMember()
	if err != nil {
		return err
	}
	leagueID := member.LeagueID()

	cli.Heading("Recompensa diaria")
	catalogue, err := member.Global().DailyRewards(time.Hour)
	if err != nil {
		return err
	}
	for _, reward := range catalogue {
		fmt.Printf("  %-8s %12s  ·  %d al dia\n", reward.LeagueType,
			cli.Money(reward.Money), reward.DailyLimit)
	}
	limit := api.DailyLimit(catalogue)

	status, err := member.DailyRewardStatus()
	if errors.Is(err, api.ErrRewardTaken) {
		fmt.Println("\nHoy ya esta cobrada.")
		return rewards.Open(config.Default()).Stamp(leagueID)
	}
	if err != nil {
		return err
	}
	fmt.Printf("\nHoy: %d de %d cobradas\n", status.Redeemed, limit)
	if status.Redeemed >= limit {
		fmt.Println("Ya no queda nada por cobrar hoy.")
		return rewards.Open(config.Default()).Stamp(leagueID)
	}
	if !*claim {
		fmt.Println("Queda por cobrar. `fantasy reward --claim` la cobra.")
		return nil
	}

	before := 0.0
	if money, err := member.Money(0); err == nil {
		before = money.TeamMoney
	}
	guard := writes.NewGuard(member)
	if _, err := guard.Do("claim_daily_reward", writes.Args{},
		writes.Player{Name: "recompensa diaria"}, true); err != nil {
		return err
	}
	if err := rewards.Open(config.Default()).Stamp(leagueID); err != nil {
		return err
	}
	// The claim answers with no amount, so what it was worth is the difference in the balance.
	if money, err := member.Money(0); err == nil && before > 0 {
		fmt.Printf("Cobrada: %s (saldo %s)\n", cli.Money(money.TeamMoney-before),
			cli.Money(money.TeamMoney))
		return nil
	}
	fmt.Println("Cobrada.")
	return nil
}

// --- favourites, always, raid -----------------------------------------------------------

// cmdFav reads and sets the app's own favourites, the same list the page's star writes.
func cmdFav(args []string) error {
	state, err := loadWorld(15, false)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		cli.Heading("Favoritos")
		rows := [][]string{}
		for _, player := range state.Universe.Players {
			if player.Starred {
				rows = append(rows, []string{player.ID, player.Name})
			}
		}
		sort.Slice(rows, func(one, two int) bool { return rows[one][1] < rows[two][1] })
		fmt.Println(cli.Table([]string{"id", "jugador"}, rows, nil))
		return nil
	}

	action, name := args[0], strings.Join(args[1:], " ")
	if name == "" {
		return fmt.Errorf("uso: fav <add|rm> <nombre>")
	}
	if action != "add" && action != "rm" {
		return fmt.Errorf("no se que es '%s': usa add o rm", action)
	}
	query := matching.Normalize(name)
	var found map[string]any
	for _, player := range state.Players {
		if strings.Contains(matching.Normalize(text(player["name"])), query) {
			found = player
			break
		}
	}
	if found == nil {
		fmt.Println(cli.Red(fmt.Sprintf("no encuentro a '%s'", name)))
		return nil
	}

	call, err := writes.Build("favourite", state.Member, writes.Args{
		PlayerID: text(found["id"]), Favourite: action == "add"})
	if err != nil {
		return err
	}
	if _, err := state.Member.Send(api.Call(call)); err != nil {
		return err
	}
	state.Member.Invalidate(writes.Operations["favourite"].Effects...)
	if action == "add" {
		fmt.Println(cli.Green(fmt.Sprintf("%s marcado como favorito", text(found["name"]))))
	} else {
		fmt.Printf("Quitado: %s\n", text(found["name"]))
	}
	return nil
}

func cmdAlways(args []string) error {
	flags := flag.NewFlagSet("always", flag.ContinueOnError)
	minPrice := flags.Float64("min", 0, "precio minimo al listarlo")
	accept := flags.Float64("accept", 0, "aceptar ofertas desde este importe")
	auto := flags.Bool("auto", false, "vender cuando la oferta sea buena")
	if err := flags.Parse(args); err != nil {
		return err
	}
	rest := flags.Args()

	armed, err := policies.Open(config.Default()).Load()
	if err != nil {
		return err
	}

	if len(rest) == 0 || rest[0] == "list" {
		cli.Heading("Siempre en mercado")
		rows := make([][]string, 0, len(armed))
		for _, id := range policies.SortedIDs(armed) {
			policy := armed[id]
			sells := "no vendo solo"
			if policy.AcceptAbove != nil && *policy.AcceptAbove != 0 {
				sells = cli.Money(*policy.AcceptAbove)
			} else if policy.AutoSell {
				sells = "cuando la oferta sea buena"
			}
			floor := "-"
			if policy.MinPrice != nil && *policy.MinPrice != 0 {
				floor = cli.Money(*policy.MinPrice)
			}
			rows = append(rows, []string{fallbackText(policy.Name, id), floor, sells})
		}
		fmt.Println(cli.Table([]string{"jugador", "precio minimo", "vendo solo si"}, rows,
			map[int]bool{1: true, 2: true}))

		state, err := loadWorld(15, true)
		if err != nil {
			return err
		}
		plan := policies.Plan(state.Players, armed, time.Now())
		if len(plan) > 0 {
			cli.Heading("Que haria ahora mismo")
			planRows := make([][]string, 0, len(plan))
			for _, action := range plan {
				amount := "-"
				if value, ok := asFloatValue(action["amount"]); ok {
					amount = cli.Money(value)
				}
				planRows = append(planRows, []string{text(action["name"]),
					text(action["action"]), amount, text(action["why"])})
			}
			fmt.Println(cli.Table([]string{"jugador", "accion", "importe", "motivo"}, planRows,
				map[int]bool{2: true}))
			fmt.Println(cli.Dim("  Se ejecuta en el proximo refresco del servidor; " +
				"con --read-only no."))
		}
		return nil
	}

	action, name := rest[0], strings.Join(rest[1:], " ")
	if action == "rm" && name != "" {
		state, err := loadWorld(15, false)
		if err != nil {
			return err
		}
		id, label := findMine(state.Players, name)
		if id == "" {
			fmt.Println(cli.Red(fmt.Sprintf("'%s' no esta en tu plantilla.", name)))
			return nil
		}
		if _, existed := armed[id]; !existed {
			fmt.Printf("No estaba: %s\n", label)
			return nil
		}
		// Only the listing side: a shield or a raid booked on him is another instruction.
		if err := policies.Open(config.Default()).Clear(id, "listing"); err != nil {
			return err
		}
		fmt.Printf("Quitado: %s\n", label)
		return nil
	}

	if action != "add" {
		name = strings.TrimSpace(strings.Join(rest, " "))
	}
	if name == "" {
		return fmt.Errorf("uso: always [add|rm] <nombre> [--min N] [--accept N] [--auto]")
	}
	state, err := loadWorld(15, true)
	if err != nil {
		return err
	}
	id, label := findMine(state.Players, name)
	if id == "" {
		fmt.Println(cli.Red(fmt.Sprintf("'%s' no esta en tu plantilla.", name)))
		return nil
	}

	var value float64
	for _, row := range state.Players {
		if text(row["id"]) == id {
			value = number(row["value"])
		}
	}
	policy, err := policies.Open(config.Default()).Set(id, func(policy *policies.Policy) {
		policy.Name, policy.AlwaysList = label, true
		if *minPrice != 0 {
			policy.MinPrice = minPrice
		} else if policy.MinPrice == nil {
			policy.MinPrice = &value
		}
		if *accept != 0 {
			policy.AcceptAbove = accept
		}
		if *auto {
			policy.AutoSell = true
		}
	})
	if err != nil {
		return err
	}

	tail := "no lo vendo solo; con --auto o --accept <importe> lo autorizas."
	if policy.AcceptAbove != nil && *policy.AcceptAbove != 0 {
		tail = fmt.Sprintf("acepto ofertas desde %s.", cli.Money(*policy.AcceptAbove))
	} else if policy.AutoSell {
		tail = "vendo en cuanto la oferta sea buena."
	}
	fmt.Println(cli.Green(fmt.Sprintf("%s: siempre en mercado a %s, %s", label,
		cli.Money(*policy.MinPrice), tail)))
	return nil
}

func cmdRaid(args []string) error {
	flags := flag.NewFlagSet("raid", flag.ContinueOnError)
	maxPay := flags.Float64("max", 0, "pago maximo")
	if err := flags.Parse(args); err != nil {
		return err
	}
	rest := flags.Args()
	armed, err := policies.Open(config.Default()).Load()
	if err != nil {
		return err
	}

	if len(rest) == 0 || rest[0] == "list" {
		state, err := loadWorld(15, true)
		if err != nil {
			return err
		}
		cli.Heading("Clausulazos programados")
		plan := policies.RaidPlan(state.Players, armed, state.Cash,
			clauseWindow(state.Universe.Schedule))
		rows := make([][]string, 0, len(plan))
		for _, action := range plan {
			rows = append(rows, []string{text(action["name"]), text(action["owner"]),
				cli.Money(action["clause"]), cli.Money(action["max_pay"]),
				text(action["action"]), text(action["why"])})
		}
		fmt.Println(cli.Table([]string{"jugador", "dueño", "clausula", "mi limite", "estado",
			"motivo"}, rows, map[int]bool{2: true, 3: true}))
		return nil
	}

	action, name := rest[0], strings.Join(rest[1:], " ")
	if action != "add" && action != "rm" {
		name, action = strings.Join(rest, " "), "add"
	}
	state, err := loadWorld(15, true)
	if err != nil {
		return err
	}
	query := matching.Normalize(name)
	var found map[string]any
	for _, player := range state.Players {
		if truthyValue(player["is_mine"]) {
			continue
		}
		if strings.Contains(matching.Normalize(text(player["name"])), query) {
			found = player
			break
		}
	}
	if found == nil {
		fmt.Println(cli.Red(fmt.Sprintf("no encuentro a ningun rival llamado '%s'", name)))
		return nil
	}
	id := text(found["id"])

	if action == "rm" {
		if err := policies.Open(config.Default()).Clear(id, "raid"); err != nil {
			return err
		}
		fmt.Printf("Quitado el clausulazo de %s\n", text(found["name"]))
		return nil
	}

	ceiling := *maxPay
	if ceiling == 0 {
		// A fifth over the clause, so a small raise by the owner does not cancel it.
		ceiling = number(found["clause"]) * 1.2
		if ceiling == 0 {
			ceiling = number(found["value"]) * 1.5
		}
	}
	if _, err := policies.Open(config.Default()).Set(id, func(policy *policies.Policy) {
		policy.Name, policy.Raid = text(found["name"]), true
		policy.MaxPay = &ceiling
		policy.Owner = text(found["owner"])
	}); err != nil {
		return err
	}
	fmt.Println(cli.Green(fmt.Sprintf(
		"%s: clausulazo programado, pago maximo %s. Se paga en cuanto se libere y solo si "+
			"sigue por debajo de ese importe.", text(found["name"]), cli.Money(ceiling))))
	return nil
}

// --- leagues ----------------------------------------------------------------------------

// cmdRules shows and edits the house rules of the current league. They live per league id
// because the next league will have agreed something else.
func cmdRules(args []string) error {
	leagueID, _, err := savedLeague()
	if err != nil {
		return err
	}
	all, err := rules.Open(config.Default()).Load()
	if err != nil {
		return err
	}
	league := all[leagueID]

	if len(args) == 0 || args[0] == "list" {
		cli.Heading("Normas de la liga " + leagueID)
		if league.HoldDays > 0 {
			fmt.Printf("  %s  no se puede vender un fichaje hasta pasados %d dias\n",
				cli.Green("se aplica"), league.HoldDays)
			if league.HoldExceptions != "" {
				fmt.Println(cli.Dim("             excepciones: " + league.HoldExceptions))
			}
		} else {
			fmt.Println(cli.Dim("  sin plazo de venta configurado"))
		}
		for _, note := range league.Notes {
			fmt.Printf("  %s     %s\n", cli.Dim("acuerdo"), note)
		}
		fmt.Println(cli.Dim("\n  fantasy rules hold <dias> [excepciones]   ·   fantasy rules note <texto>"))
		return nil
	}

	switch args[0] {
	case "hold":
		if len(args) < 2 {
			return fmt.Errorf("uso: rules hold <dias> [excepciones]")
		}
		days, err := strconv.Atoi(args[1])
		if err != nil || days < 0 {
			return fmt.Errorf("'%s' no es un numero de dias", args[1])
		}
		league.HoldDays = days
		if len(args) > 2 {
			league.HoldExceptions = strings.Join(args[2:], " ")
		}
	case "note":
		if len(args) < 2 {
			return fmt.Errorf("uso: rules note <texto>")
		}
		league.Notes = append(league.Notes, strings.Join(args[1:], " "))
	case "clear":
		league = rules.League{}
	default:
		return fmt.Errorf("no se que es '%s': usa list, hold, note o clear", args[0])
	}

	all[leagueID] = league
	if err := rules.Open(config.Default()).Save(all); err != nil {
		return err
	}
	fmt.Println(cli.Green("guardado"))
	return cmdRules(nil)
}

func cmdLeagues(args []string) error {
	leagues, err := api.AccountOf(config.Default()).Leagues(time.Hour)
	if err != nil {
		return err
	}
	cli.Heading("Tus ligas")
	rows := make([][]string, 0, len(leagues))
	for _, league := range leagues {
		rows = append(rows, []string{text(league["id"]), text(league["name"]),
			fmt.Sprintf("%d", int(number(league["teamsNumber"])))})
	}
	fmt.Println(cli.Table([]string{"id", "liga", "equipos"}, rows, map[int]bool{2: true}))
	fmt.Println(cli.Dim("  Se recuerda la primera que uses: settings.json"))
	return nil
}

// --- small helpers ----------------------------------------------------------------------

func findMine(players []map[string]any, name string) (string, string) {
	query := matching.Normalize(name)
	for _, player := range players {
		if !truthyValue(player["is_mine"]) {
			continue
		}
		if strings.Contains(matching.Normalize(text(player["name"])), query) ||
			strings.Contains(matching.Normalize(text(player["full_name"])), query) {
			return text(player["id"]), text(player["name"])
		}
	}
	return "", ""
}

func fallbackText(value, other string) string {
	if value != "" {
		return value
	}
	return other
}

func mapFrom(value any) map[string]any {
	if row, ok := value.(map[string]any); ok {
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
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

func asFloatValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case *float64:
		if typed == nil {
			return 0, false
		}
		return *typed, true
	case int:
		return float64(typed), true
	case *int:
		if typed == nil {
			return 0, false
		}
		return float64(*typed), true
	// The plan writes its amounts as int64. Without these every automatic operation travelled
	// with amount zero.
	case int64:
		return float64(typed), true
	case *int64:
		if typed == nil {
			return 0, false
		}
		return float64(*typed), true
	}
	return 0, false
}

func number(value any) float64 {
	amount, _ := asFloatValue(value)
	return amount
}

func truthyValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case *bool:
		return typed != nil && *typed
	case float64:
		return typed != 0
	}
	return false
}

// myEleven is the squad as a lineup decision reads it, and how many of mine it had to leave
// out. The id is the squad slot, not the player: the lineup call travels with playerTeamId and
// answers 400 without it, so a player missing one cannot be placed at all -- and a lineup
// built from a squad with holes in it would bench somebody for no reason, which is why the
// count comes back too.
func myEleven(universe *model.Universe) ([]eleven.Player, int) {
	var squad []eleven.Player
	missing := 0
	for _, player := range universe.Players {
		if !player.IsMine {
			continue
		}
		if player.PlayerTeamID == nil || *player.PlayerTeamID == "" {
			missing++
			continue
		}
		squad = append(squad, eleven.Player{ID: *player.PlayerTeamID, Name: player.Name,
			Position: player.PositionID, XPts: player.XPts, Available: player.Available})
	}
	return squad, missing
}

// savedLineup is who is on the pitch right now and the shape they are in. The four lines all
// come back as lists on the way in, keeper included, which is not how they go out.
func savedLineup(member *api.Member) ([]string, string, error) {
	payload, err := member.OwnLineup(time.Minute)
	if err != nil {
		return nil, "", err
	}
	formation := mapFrom(payload["formation"])
	var starters []string
	for _, line := range api.LineupLines {
		for _, slot := range listFrom(formation[line]) {
			if id := text(mapFrom(slot)["playerTeamId"]); id != "" {
				starters = append(starters, id)
			}
		}
	}
	var numbers []string
	for _, value := range listFrom(formation["tacticalFormation"]) {
		numbers = append(numbers, text(value))
	}
	return starters, strings.Join(numbers, "-"), nil
}

func listFrom(value any) []any {
	if items, ok := value.([]any); ok {
		return items
	}
	return nil
}

// cmdLineup says who is on the pitch, who cannot play and what the best legal eleven would be.
// With --fix it saves it, which is the same write the page's pitch does.
func cmdLineup(args []string) error {
	flags := flag.NewFlagSet("lineup", flag.ContinueOnError)
	fix := flags.Bool("fix", false, "guardar el mejor once")
	if err := flags.Parse(args); err != nil {
		return err
	}
	state, err := loadWorld(15, false)
	if err != nil {
		return err
	}
	squad, _ := myEleven(state.Universe)
	if len(squad) == 0 {
		fmt.Println(cli.Red("Necesito sesion y liga para ver tu alineacion."))
		return nil
	}
	saved, was, err := savedLineup(state.Member)
	if err != nil {
		return err
	}
	byID := map[string]eleven.Player{}
	for _, player := range squad {
		byID[player.ID] = player
	}

	cli.Heading("Alineacion")
	playing := eleven.Playable(saved, squad)
	fmt.Printf("  Guardada    : %s, %d de 11 pueden jugar\n", was, playing)
	for _, id := range saved {
		if player := byID[id]; player.ID != "" && !player.Available {
			fmt.Printf("  %s %s\n", cli.Red("no juega:"), player.Name)
		}
	}

	best, complete := eleven.Best(squad)
	fmt.Printf("  Mejor legal : %s, %d de 11", best.Shape.Name, best.Starters())
	if !complete {
		fmt.Print(" (no hay disponibles para cubrir el resto)")
	}
	fmt.Println()

	if best.Starters() <= playing {
		fmt.Println("\nLa que tienes ya pone a tantos como se puede. No la toco.")
		return nil
	}
	if !*fix {
		fmt.Printf("\nCambiando a %s pondrias %d en vez de %d. `fantasy lineup --fix` lo guarda.\n",
			best.Shape.Name, best.Starters(), playing)
		return nil
	}

	guard := writes.NewGuard(state.Member)
	if _, err := guard.Do("save_lineup", writes.Args{Goalkeeper: best.Keeper,
		Defender: best.Defence, Midfield: best.Middle, Striker: best.Attack,
		Formation: best.Shape.Numbers()},
		writes.Player{Name: "tu alineacion"}, true); err != nil {
		return err
	}
	fmt.Printf("Guardada: %s con %d titulares.\n", best.Shape.Name, best.Starters())
	return nil
}
