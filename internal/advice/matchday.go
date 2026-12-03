package advice

import (
	"sort"
	"sync"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/eleven"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

// Matchday is how the matchday in play is going, for the whole league.
//
// The thing a scoreboard cannot say on its own: forty-eight points with everybody played and
// thirty-nine with six men still to kick off are not the same afternoon, and a table of the
// moment claims they are. In a real matchday the league's own order and the order it will finish
// in were completely different, so every row carries what is still to come beside what is
// already scored.
//
// The points are the game's own livePoints rather than anything reconstructed here. Checked
// against the per-manager totals the week-scoped lineup route serves: all thirteen agree to the
// point.
//
// What is still to come is the xPts of the men in each manager's saved eleven whose match has not
// kicked off. Only for a manager whose lineup could not be read does it fall back to a ceiling:
// the best eleven of his squad still to play, injured and suspended men left out.
func Matchday(universe Row, now time.Time) Row {
	week := mapOf(universe["week"])
	current := int(number(week["weekNumber"]))
	fixtures := weekFixtures(universe, current)
	if len(fixtures) == 0 {
		return nil
	}

	// Judged by kick-off, never by the match state: the calendar is cached for hours, so its
	// states go stale, and a kick-off time does not move.
	pendingClub := map[string]bool{}
	pending := []Row{}
	played := 0
	inPlay := []string{}
	for _, fixture := range fixtures {
		when, err := time.Parse(time.RFC3339, text(fixture["kickoff"]))
		if err != nil || !when.After(now) {
			played++
			if err == nil && now.Before(when.Add(schedule.MatchWindow)) &&
				int(number(fixture["state"])) != schedule.FinishedMatch {
				inPlay = append(inPlay, text(fixture["local_id"]), text(fixture["visitor_id"]))
			}
			continue
		}
		pendingClub[text(fixture["local_id"])] = true
		pendingClub[text(fixture["visitor_id"])] = true
		pending = append(pending, fixture)
	}
	sort.SliceStable(pending, func(one, two int) bool {
		return text(pending[one]["kickoff"]) < text(pending[two]["kickoff"])
	})

	teams := mapOf(universe["league_teams"])
	if len(teams) == 0 {
		return nil
	}
	mine := text(universe["my_team_id"])

	byID := map[string]Row{}
	for _, player := range rowsOf(universe["players"]) {
		byID[text(player["id"])] = player
	}
	fielded := map[string][]Row{}
	for teamID, value := range mapOf(universe["lineups"]) {
		shirts := rowsOf(value)
		if len(shirts) == 0 {
			continue
		}
		fielded[teamID] = []Row{}
		for _, shirt := range shirts {
			if !pendingClub[text(shirt["team_id"])] {
				continue
			}
			// An injured man in the eleven stays: his xPts already says he will score next to
			// nothing, and he still takes the place.
			player := Row{"id": shirt["id"], "name": shirt["name"], "xpts": 0.0}
			if known := byID[text(shirt["id"])]; known != nil {
				player["xpts"] = known["xpts"]
			}
			fielded[teamID] = append(fielded[teamID], player)
		}
	}

	waiting := map[string][]Row{}
	for _, player := range rowsOf(universe["players"]) {
		owner := text(player["owner_team_id"])
		if owner == "" || !pendingClub[text(player["team_id"])] {
			continue
		}
		// A man who is injured or suspended has a match ahead of him and is not going to play in
		// it, so counting him as pending would promise points nobody is going to score.
		if !truthy(player["available"]) {
			continue
		}
		waiting[owner] = append(waiting[owner], player)
	}

	managers := make([]Row, 0, len(teams))
	for key, value := range teams {
		team := mapOf(value)
		if team == nil {
			continue
		}
		teamID := text(team["team_id"])
		if teamID == "" {
			teamID = key
		}
		if lineup, known := fielded[teamID]; known {
			managers = append(managers, standing(team, teamID, teamID == mine, lineup,
				"alineacion"))
			continue
		}
		managers = append(managers, standing(team, teamID, teamID == mine,
			ceiling(waiting[teamID]), "techo"))
	}

	rank(managers, "points")
	rank(managers, "projection")
	sort.SliceStable(managers, func(one, two int) bool {
		first, second := number(managers[one]["points"]), number(managers[two]["points"])
		if first != second {
			return first > second
		}
		return text(managers[one]["team_id"]) < text(managers[two]["team_id"])
	})

	ranks := make(map[string]int, len(managers))
	for _, manager := range managers {
		ranks[text(manager["team_id"])] = int(number(manager["points_rank"]))
	}
	moves := liveMoves.observe(current, ranks)
	for _, manager := range managers {
		manager["move"] = moves[text(manager["team_id"])]
	}

	return Row{
		"week": current, "managers": managers,
		"matches": len(fixtures), "played": played,
		"in_play": len(inPlay) / 2, "in_play_clubs": inPlay,
		"pending_matches": pending,
		// Live while a single match of it is still to come: that is what makes the difference
		// between a standing and a result.
		"live":   len(pending) > 0,
		"closes": week["closingWeekDate"],
	}
}

// standing is one manager's afternoon: what he has scored, who he has left, and where the two
// together would leave him. The source says whether who he has left is his saved eleven or the
// ceiling of his squad.
func standing(team Row, teamID string, isMine bool, waiting []Row, source string) Row {
	sort.SliceStable(waiting, func(one, two int) bool {
		first, second := number(waiting[one]["xpts"]), number(waiting[two]["xpts"])
		if first != second {
			return first > second
		}
		return text(waiting[one]["id"]) < text(waiting[two]["id"])
	})
	toCome := 0.0
	names := make([]string, 0, len(waiting))
	for _, player := range waiting {
		toCome += number(player["xpts"])
		names = append(names, text(player["name"]))
	}

	manager := text(team["manager"])
	if manager == "" {
		manager = text(team["name"])
	}
	if manager == "" {
		manager = teamID
	}

	// livePoints absent is not zero points: the standings simply do not carry a figure for a
	// manager who has nothing on the pitch, and printing a nought would read as a bad matchday
	// rather than as no matchday at all.
	points, reported := 0.0, false
	if live := team["live_points"]; live != nil {
		points, reported = number(live), true
	}

	return Row{
		"team_id": teamID, "manager": manager, "is_me": isMine,
		"position": team["position"], "season_points": team["points"],
		"points": points, "reported": reported,
		"waiting": len(waiting), "to_come": toCome, "waiting_names": names,
		"projection": points + toCome, "source": source,
		// Nobody left to play: his matchday is over whatever the rest of the league still does.
		"done": len(waiting) == 0,
	}
}

// ceiling is the best legal eleven a manager could still field from the men yet to play: only
// eleven score, and only in a formation.
func ceiling(waiting []Row) []Row {
	players := make([]eleven.Player, 0, len(waiting))
	byID := map[string]Row{}
	for _, player := range waiting {
		id := text(player["id"])
		byID[id] = player
		players = append(players, eleven.Player{ID: id, Name: text(player["name"]),
			Position: int(number(player["position_id"])), XPts: number(player["xpts"]),
			Available: true})
	}
	choice, _ := eleven.Best(players)
	out := make([]Row, 0, 11)
	for _, id := range choice.IDs() {
		out = append(out, byID[id])
	}
	return out
}

// rank writes the position each manager holds by one measure, so the table can show that the
// order it is sorted in is not the order it will end in.
func rank(managers []Row, key string) {
	order := append([]Row(nil), managers...)
	sort.SliceStable(order, func(one, two int) bool {
		first, second := number(order[one][key]), number(order[two][key])
		if first != second {
			return first > second
		}
		return text(order[one]["team_id"]) < text(order[two]["team_id"])
	})
	for index, row := range order {
		row[key+"_rank"] = index + 1
	}
}

// weekFixtures is that matchday's matches. The live fixture list is this matchday's by
// construction and carries no number of its own, so the tagged schedule is only the fallback.
func weekFixtures(universe Row, week int) []Row {
	if rows := rowsOf(universe["fixtures"]); len(rows) > 0 {
		return rows
	}
	out := []Row{}
	for _, fixture := range rowsOf(universe["schedule"]) {
		if int(number(fixture["week"])) == week {
			out = append(out, fixture)
		}
	}
	return out
}

// rankMoves remembers the matchday's previous order, so each row can say how many places the
// last change moved it. A move stays until the order changes again: one refresh later it would
// otherwise vanish before anybody saw it.
type rankMoves struct {
	mu    sync.Mutex
	week  int
	last  map[string]int
	moves map[string]int
}

var liveMoves = &rankMoves{}

func (r *rankMoves) observe(week int, ranks map[string]int) map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if week != r.week || r.last == nil {
		r.week, r.last, r.moves = week, ranks, map[string]int{}
		return r.moves
	}
	changed := false
	for team, rank := range ranks {
		if r.last[team] != rank {
			changed = true
			break
		}
	}
	if changed {
		moves := make(map[string]int, len(ranks))
		for team, rank := range ranks {
			if before, known := r.last[team]; known {
				moves[team] = before - rank
			}
		}
		r.last, r.moves = ranks, moves
	}
	return r.moves
}
