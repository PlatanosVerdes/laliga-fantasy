package model

import (
	"log/slog"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/api"
)

// LogSettle is how long after a move a copy can still predate it: the squad read a second
// after the log entry may come from before the API applied the transfer.
const LogSettle = 30 * time.Second

// LogStaleTags is everything a line of the league log can move: the squads and standings of
// both managers, their cash and the offers on their players.
var LogStaleTags = []string{"squad", "standing", "money", "offers"}

// LatestEvent is when the newest line of the log happened.
func LatestEvent(events []map[string]any) (time.Time, bool) {
	var latest time.Time
	for _, event := range events {
		source := event
		if raw, ok := event["raw"].(map[string]any); ok {
			source = raw
		}
		when, err := parseLogTime(text(source["createdAt"]))
		if err == nil && when.After(latest) {
			latest = when
		}
	}
	return latest, !latest.IsZero()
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
// predates its latest line, whoever made the move: a rival buying from another rival changes
// two squads and two balances that no write of ours invalidates.
func syncWithLog(member *api.Member) {
	events, err := member.League().ActivityRaw(0, 0, true)
	if err != nil {
		slog.Warn("league log unreadable before the build", "reason", err.Error())
		return
	}
	latest, ok := LatestEvent(events)
	if !ok {
		return
	}
	if dropped := member.InvalidateOlderThan(latest.Add(LogSettle), LogStaleTags...); dropped > 0 {
		slog.Info("copies older than the league log dropped", "latest", latest.Format(time.RFC3339),
			"files", dropped)
	}
}
