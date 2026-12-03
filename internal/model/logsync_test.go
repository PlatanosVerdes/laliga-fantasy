package model

import (
	"testing"
	"time"
)

func TestLatestEventReadsEveryDateShape(t *testing.T) {
	events := []map[string]any{
		{"id": "a", "createdAt": "2026-12-03T13:17:42+01:00"},
		{"raw": map[string]any{"id": "b", "createdAt": "2026-12-03T14:26:28+01:00"}},
		{"id": "c", "createdAt": "2026-12-03T09:00:00"},
		{"id": "d"},
	}
	latest, ok := LatestEvent(events)
	want := time.Date(2026, 12, 3, 13, 26, 28, 0, time.UTC)
	if !ok || !latest.Equal(want) {
		t.Errorf("latest %v %v, want %v", latest, ok, want)
	}
	if _, ok := LatestEvent(nil); ok {
		t.Error("an empty log reported a latest move")
	}
}
