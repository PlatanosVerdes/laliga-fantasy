package model

import "testing"

func TestReconstructCashKeepsOwnUnloggedSpendOffRivals(t *testing.T) {
	price := 5_000_000.0
	buyer, seller := "me", "rival"
	events := []Event{{TypeID: 31, User1: buyer, Amount: &price}}
	teams := func() map[string]*LeagueTeam {
		return map[string]*LeagueTeam{
			"t1": {TeamID: "t1", UserID: buyer},
			"t2": {TeamID: "t2", UserID: seller},
		}
	}

	before := teams()
	cash := 95_000_000.0
	ReconstructCash(events, before, "t1", &cash, 0)

	after := teams()
	raised := 400_000.0
	cash -= raised
	ReconstructCash(events, after, "t1", &cash, raised)

	if after["t1"].EstimatedCash != cash {
		t.Fatalf("own cash = %v, want the measured %v", after["t1"].EstimatedCash, cash)
	}
	if after["t2"].EstimatedCash != before["t2"].EstimatedCash {
		t.Fatalf("rival cash moved from %v to %v after a clause raise of ours",
			before["t2"].EstimatedCash, after["t2"].EstimatedCash)
	}

	unrecorded := teams()
	ReconstructCash(events, unrecorded, "t1", &cash, 0)
	if unrecorded["t2"].EstimatedCash != before["t2"].EstimatedCash-raised {
		t.Fatalf("without the record the raise should still leak, got %v",
			unrecorded["t2"].EstimatedCash)
	}
}
