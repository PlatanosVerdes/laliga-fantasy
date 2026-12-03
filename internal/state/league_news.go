package state

import (
	"math"
	"sort"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/model"
)

// NewsLimit is how many moves one notice lists; after a long gap the rest are only counted.
const NewsLimit = 6

// Move is one new line of the league log, as the page words it.
type Move struct {
	Kind       string   `json:"kind"`
	TypeID     int      `json:"type_id"`
	Player     string   `json:"player,omitempty"`
	Buyer      string   `json:"buyer,omitempty"`
	Seller     string   `json:"seller,omitempty"`
	Actor      string   `json:"actor,omitempty"`
	Amount     *float64 `json:"amount,omitempty"`
	Clausulazo bool     `json:"clausulazo,omitempty"`
}

// CashMove is a rival whose cash the rebuild changed; ours is already in the effect notice.
type CashMove struct {
	Manager string  `json:"manager"`
	Before  float64 `json:"before"`
	After   float64 `json:"after"`
	Delta   float64 `json:"delta"`
}

type teamCash struct {
	manager string
	cash    float64
}

func (s *State) teamCash() map[string]teamCash {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.universe == nil {
		return nil
	}
	return cashOf(s.universe)
}

func cashOf(universe *model.Universe) map[string]teamCash {
	out := make(map[string]teamCash, len(universe.LeagueTeams))
	for id, team := range universe.LeagueTeams {
		name := id
		if team.Manager != nil && *team.Manager != "" {
			name = *team.Manager
		} else if team.Name != nil && *team.Name != "" {
			name = *team.Name
		}
		out[id] = teamCash{manager: name, cash: team.EstimatedCash}
	}
	return out
}

// LeagueNews is what a rebuild learnt about the league: the new log lines and every balance
// that moved. A first build, with nothing to compare against, has no news.
func LeagueNews(fresh []model.Event, before map[string]teamCash, after *model.Universe) ([]Move, int, []CashMove) {
	moves := make([]Move, 0, len(fresh))
	for _, event := range fresh {
		move := Move{Kind: event.Kind, TypeID: event.TypeID, Actor: event.Actor,
			Amount: event.Amount, Clausulazo: event.Clausulazo}
		if event.Player != nil {
			move.Player = *event.Player
		}
		if event.Buyer != nil {
			move.Buyer = *event.Buyer
		}
		if event.Seller != nil {
			move.Seller = *event.Seller
		}
		moves = append(moves, move)
	}
	more := 0
	if len(moves) > NewsLimit {
		more = len(moves) - NewsLimit
		moves = moves[:NewsLimit]
	}

	var cash []CashMove
	if before != nil && after != nil {
		mine := ""
		if after.MyTeamID != nil {
			mine = *after.MyTeamID
		}
		for id, now := range cashOf(after) {
			then, known := before[id]
			if !known || id == mine || math.Round(then.cash) == math.Round(now.cash) {
				continue
			}
			cash = append(cash, CashMove{Manager: now.manager, Before: then.cash, After: now.cash, Delta: now.cash - then.cash})
		}
		sort.Slice(cash, func(i, j int) bool {
			return math.Abs(cash[i].Delta) > math.Abs(cash[j].Delta)
		})
	}
	return moves, more, cash
}

func (s *State) reportLeague(version int, fresh []model.Event, before map[string]teamCash) {
	s.mu.RLock()
	universe := s.universe
	s.mu.RUnlock()
	moves, more, cash := LeagueNews(fresh, before, universe)
	if len(moves) == 0 && len(cash) == 0 {
		return
	}
	s.announce(map[string]any{"type": "league", "version": version, "moves": moves,
		"more": more, "cash": cash})
}
