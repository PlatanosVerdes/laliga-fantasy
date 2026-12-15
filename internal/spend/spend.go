// Package spend keeps what our team paid off the league log (clause raises): rivals' cash is
// anchored on ours, so without it every such payment would be charged to the whole league.
package spend

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
)

// Unlogged lists the operations whose cost the league log does not show.
var Unlogged = map[string]bool{"raise_clause": true}

type Store struct {
	profile config.Profile
	mu      sync.Mutex
}

var (
	openMu sync.Mutex
	opened = map[string]*Store{}
)

func Open(profile config.Profile) *Store {
	openMu.Lock()
	defer openMu.Unlock()
	if store := opened[profile.SpendFile]; store != nil {
		return store
	}
	store := &Store{profile: profile}
	opened[profile.SpendFile] = store
	return store
}

func (s *Store) load() (map[string]float64, error) {
	totals := map[string]float64{}
	body, err := os.ReadFile(s.profile.SpendFile)
	if errors.Is(err, fs.ErrNotExist) {
		return totals, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &totals); err != nil {
		return nil, err
	}
	return totals, nil
}

// Total is what this league's team has spent off the log so far.
func (s *Store) Total(leagueID string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	totals, err := s.load()
	if err != nil {
		return 0
	}
	return totals[leagueID]
}

// Add records a payment. A file that no longer parses is refused rather than overwritten, or
// the history it held would be lost for good.
func (s *Store) Add(leagueID string, amount float64) error {
	if amount <= 0 {
		return nil
	}
	if err := s.profile.EnsureDirs(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	totals, err := s.load()
	if err != nil {
		return err
	}
	totals[leagueID] += amount
	body, err := json.MarshalIndent(totals, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.profile.SpendFile, body, 0o600)
}
