package policies

import (
	"testing"
	"time"
)

func TestShortWhenReadsUTCStampsInLocalTime(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skip("no tzdata")
	}
	saved := time.Local
	time.Local = madrid
	defer func() { time.Local = saved }()

	for _, stamp := range []string{"2026-12-19T12:58:00Z", "2026-12-19T13:58:00+01:00"} {
		if got, want := shortWhen(stamp), "el sab 19/12 a las 13:58"; got != want {
			t.Errorf("shortWhen(%q) = %q, want %q", stamp, got, want)
		}
	}
}
