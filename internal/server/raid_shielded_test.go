package server

import (
	"strings"
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/policies"
)

// A rival's shield delays a clausulazo, it does not forbid scheduling one.
func TestAShieldedRivalCanStillBeRaidedLater(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skip(err)
	}
	local := time.Local
	time.Local = madrid
	t.Cleanup(func() { time.Local = local })
	s := &Server{}
	player := map[string]any{"id": "2965", "name": "M. Loureiro", "owner": "La rataneta",
		"shielded": true, "shielded_until": "2026-12-17T22:41:49+01:00", "clause": 5602117.0}
	actions := s.actions(player, nil, map[string]policies.Policy{}, nil, nil, 5602117, 14e6)
	for _, action := range actions {
		if action["op"] == "raid" {
			if note := text(action["note"]); !strings.Contains(note, "blindado hasta 17/12 22:41") {
				t.Errorf("note %q does not say when the shield ends", note)
			}
			return
		}
	}
	t.Fatalf("no raid action for a shielded rival: %v", actions)
}
