package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/config"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/httpx"
	"github.com/PlatanosVerdes/laliga-fantasy/internal/httpx/httpxtest"
)

// One hung answer held a pull to refresh for 27 s: a probe read gives up early and asks again.
func TestAProbeReadRetriesAHungAnswerInsteadOfWaiting(t *testing.T) {
	fake := httpxtest.New(t)
	answered := 0
	fake.Handle("GET /api"+config.CMP+"/week/current", func(writer http.ResponseWriter, request *http.Request) {
		answered++
		if answered == 1 {
			select {
			case <-request.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		_, _ = writer.Write([]byte(`{"weekNumber":9}`))
	})
	t.Cleanup(httpx.SetTransport(fake))
	t.Cleanup(httpx.SetQueue(httpx.NewQueue(nil, httpx.DefaultLimits(), nil)))
	saved := ProbeTimeout
	ProbeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ProbeTimeout = saved })

	started := time.Now()
	week, err := NewGlobal().At(httpx.Probe).CurrentWeek(0)
	if err != nil || week.WeekNumber != 9 {
		t.Fatalf("week %+v, %v", week, err)
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("the probe waited %v on a hung answer", took)
	}
}
