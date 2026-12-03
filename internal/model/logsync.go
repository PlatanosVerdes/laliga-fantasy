package model

import (
	"log/slog"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
)

// LogSettle is how long after a move a copy can still predate it: the squad read a second
// after the log entry may come from before the API applied the transfer.
const LogSettle = 30 * time.Second

// LogMoves is when the log last touched each team, and the league as a whole. A line whose
// manager is not in the standings touches every team, since there is no telling whose it is.
type LogMoves struct {
	Latest time.Time
	Teams  map[string]time.Time
	All    time.Time
}

// ReadLogMoves maps each line to the teams of the managers it names.
func ReadLogMoves(events []map[string]any, teamOfUser map[string]string) LogMoves {
	moves := LogMoves{Teams: map[string]time.Time{}}
	for _, event := range events {
		source := event
		if raw, ok := event["raw"].(map[string]any); ok {
			source = raw
		}
		when, err := parseLogTime(text(source["createdAt"]))
		if err != nil {
			continue
		}
		moves.Latest = later(moves.Latest, when)
		for _, user := range []string{text(source["user1Id"]), text(source["user2Id"])} {
			if user == "" {
				continue
			}
			team, known := teamOfUser[user]
			if !known {
				moves.All = later(moves.All, when)
				continue
			}
			moves.Teams[team] = later(moves.Teams[team], when)
		}
	}
	return moves
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func parseLogTime(value string) (time.Time, error) {
	if when, err := time.Parse(time.RFC3339, value); err == nil {
		return when, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if when, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return when, nil
		}
	}
	return parseTime(value)
}

// syncWithLog reads the newest page of the log before anything else and drops every copy that
// predates a line touching it, whoever made the move: a rival buying from another rival changes
// two squads and two balances that no write of ours invalidates.
func syncWithLog(member *api.Member) {
	league := member.League()
	events, err := league.ActivityRaw(0, 0, true)
	if err != nil {
		slog.Warn("league log unreadable before the build", "reason", err.Error())
		return
	}
	teamOfUser := map[string]string{}
	var teams []string
	if standings, err := league.Standings(30 * time.Minute); err == nil {
		for _, entry := range standings {
			row := normalizeStanding(entry)
			if row.TeamID != "" {
				teams = append(teams, row.TeamID)
			}
			if row.UserID != "" && row.TeamID != "" {
				teamOfUser[row.UserID] = row.TeamID
			}
		}
	}
	moves := ReadLogMoves(events, teamOfUser)
	if moves.Latest.IsZero() {
		return
	}

	squads := 0
	for _, team := range teams {
		if league.DropSquadOlderThan(team, later(moves.Teams[team], moves.All).Add(LogSettle)) {
			squads++
		}
	}
	// What a squad feeds goes with the latest line anywhere; the squads themselves are dropped
	// one by one above, so they are not in this call.
	others := member.InvalidateOlderThan(moves.Latest.Add(LogSettle), "standing", "money",
		"offers", "market")
	if squads+others > 0 {
		slog.Info("copies older than the league log dropped",
			"latest", moves.Latest.Format(time.RFC3339), "squads", squads, "others", others)
	}
}
