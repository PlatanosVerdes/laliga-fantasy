// Package engine runs the refresh cycle. This is the part the port was for.
//
// In Python the same job is one loop with one sleep, so three independent timers — a
// scheduled clause opening, an auction closing, a match under way — have to be folded into
// a single next-wake and then untangled again on the way out. Here each source of work is
// a goroutine that sends on a channel, and the engine is a `select` over them. Cutting a
// wait short stops being a special case (a nudge is just another channel), and the
// serialisation that matters — never two rebuilds at once — is the one goroutine reading
// the channel rather than a lock somebody has to remember to take.
package engine

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/PlatanosVerdes/laliga-fantasy/internal/schedule"
)

// Work is one thing to do, and why. The reason travels with it because it is logged and
// shown to the user, and because a rebuild caused by a transfer is not the same event as
// one caused by a match.
type Work struct {
	Kind string // schedule.Probe | schedule.Rebuild | schedule.KindDeadline
	Why  string
}

// Deps is everything the engine needs from the outside, injected so the cycle can be
// exercised without a network or a real clock.
type Deps struct {
	// Payload returns the world as it currently stands, for the scheduler to read.
	Payload func() schedule.Payload
	// Probe answers whether anything moved, and which half did.
	Probe func() (moved bool, halves []string, err error)
	// Rebuild rebuilds the world and reports what changed.
	Rebuild func(cause string) error
	// Watchers is how many browsers are connected: with one, the cadence stays tight.
	Watchers func() int
	// LastFull is when the last full rebuild finished.
	LastFull func() time.Time
	// Now exists so a test can control the clock.
	Now func() time.Time
	// Tick is the base cadence.
	Tick time.Duration
	// Cadence, when set, is read every cycle and wins over Tick, so a clock changed from the
	// page applies on the next wait without a restart.
	Cadence func() schedule.Cadence
	// Invalidate drops caches by tag before a rebuild that needs fresher data.
	Invalidate func(tags ...string)
}

// CheckFresh is how recent a probe has to be for an on-demand check to be answered with it
// instead of asking the API again.
const CheckFresh = 15 * time.Second

// Check is what an on-demand check found: whether it asked the API at all, whether that
// rebuilt the world, and when the probe it reports on ran.
type Check struct {
	Probed  bool
	Rebuilt bool
	At      time.Time
}

type Engine struct {
	deps Deps

	nudge chan string
	check chan struct{}
	mu    sync.Mutex
	// Everyone waiting on the check under way: a pull and a tab coming back share one probe.
	checkers []chan Check
	checking bool
	// A deadline once woken for is remembered as spent: an expiry the API keeps
	// reporting as imminent must not become a loop of rebuilds.
	deadlineFloor time.Time
	next          time.Time
	nextWhy       string
	nextKind      string
	nextLive      bool
	lastProbe     time.Time
	lastLive      time.Time
	probes        int
	rebuilds      int
}

// Clocks is when the probe last ran, when our last live-match rebuild ran, and the planned
// wake-up with its kind and whether it is paced by a match of ours.
type Clocks struct {
	LastProbe time.Time
	LastLive  time.Time
	Next      time.Time
	NextKind  string
	NextLive  bool
}

func New(deps Deps) *Engine {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Tick == 0 {
		deps.Tick = 2 * time.Minute
	}
	if deps.Watchers == nil {
		deps.Watchers = func() int { return 0 }
	}
	if deps.LastFull == nil {
		deps.LastFull = func() time.Time { return time.Time{} }
	}
	if deps.Invalidate == nil {
		deps.Invalidate = func(...string) {}
	}
	return &Engine{deps: deps, nudge: make(chan string, 8), check: make(chan struct{}, 1)}
}

// Nudge cuts the current wait short. Opening the page has to tighten the cadence now, not
// at the end of a wait that was planned for an empty room.
func (e *Engine) Nudge(why string) {
	select {
	case e.nudge <- why:
	default: // already pending; one is enough
	}
}

// CheckNow probes out of turn, for somebody who has just been told something moved and is
// looking at the page. The answer arrives on the channel once the probe, and the rebuild it
// may set off, are done.
func (e *Engine) CheckNow() <-chan Check {
	answer := make(chan Check, 1)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.checking {
		e.checkers = append(e.checkers, answer)
		return answer
	}
	if !e.lastProbe.IsZero() && e.deps.Now().Sub(e.lastProbe) < CheckFresh {
		answer <- Check{At: e.lastProbe}
		return answer
	}
	e.checkers = append(e.checkers, answer)
	e.checking = true
	e.check <- struct{}{}
	return answer
}

func (e *Engine) answerCheck(rebuilt bool) {
	e.mu.Lock()
	waiting, at := e.checkers, e.lastProbe
	e.checkers, e.checking = nil, false
	e.mu.Unlock()
	for _, answer := range waiting {
		answer <- Check{Probed: true, Rebuilt: rebuilt, At: at}
	}
}

// Next reports the planned wake-up, for /healthz.
func (e *Engine) Next() (time.Time, string, int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.next, e.nextWhy, e.probes, e.rebuilds
}

// Clocks reports the timings the services panel shows.
func (e *Engine) Clocks() Clocks {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Clocks{LastProbe: e.lastProbe, LastLive: e.lastLive, Next: e.next,
		NextKind: e.nextKind, NextLive: e.nextLive}
}

func (e *Engine) cadence() schedule.Cadence {
	if e.deps.Cadence != nil {
		return e.deps.Cadence()
	}
	return schedule.Cadence{Tick: e.deps.Tick, Live: schedule.LiveTick, Ceiling: schedule.Ceiling}
}

// Run drives the cycle until the context is cancelled.
func (e *Engine) Run(ctx context.Context) {
	for {
		payload := e.deps.Payload()
		now := e.deps.Now()
		decision := schedule.NextWakeWith(payload, now, e.cadence(), e.deps.LastFull(),
			e.deps.Watchers() > 0, e.deadlineFloor)

		e.mu.Lock()
		e.next, e.nextWhy, e.nextKind = decision.At, decision.Why, decision.Kind
		e.nextLive = len(schedule.LiveMatches(payload, now, true)) > 0
		e.mu.Unlock()

		delay := decision.At.Sub(now)
		if delay < schedule.MinSleep {
			delay = schedule.MinSleep
		}
		slog.Debug("sleeping", "seconds", delay.Seconds(), "why", decision.Why,
			"kind", decision.Kind)

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case why := <-e.nudge:
			// Replan instead of finishing a wait calculated for a different world.
			timer.Stop()
			slog.Debug("wait cut short", "why", why)
			continue
		case <-e.check:
			timer.Stop()
			e.answerCheck(e.doWork(schedule.Decision{At: now, Why: "comprobación pedida",
				Kind: schedule.Probe}))
			continue
		case <-timer.C:
		}

		e.doWork(decision)
	}
}

// doWork reports whether it rebuilt.
func (e *Engine) doWork(decision schedule.Decision) bool {
	payload := e.deps.Payload()
	now := e.deps.Now()

	live := schedule.LiveMatches(payload, now, false)
	if len(live) > 0 || startsWithAny(decision.Why, "termina", "cierra la jornada") {
		// Points come from the player master, cached for six hours because it barely
		// changes — except while a match is on, when it is the only thing that changes. The
		// calendar goes too, or the copy holding the live score would outlive the match.
		// The standings carry each manager's livePoints, the matchday's own scoreboard.
		e.deps.Invalidate("players", "lineup", "week", "calendar", "standing")
	}

	if decision.Kind == schedule.KindDeadline {
		e.deadlineFloor = decision.At.Add(schedule.Lead + time.Second)
		cause := "vencimiento"
		if len(live) > 0 {
			cause = "partido"
		}
		e.rebuild(cause, decision.Why)
		return true
	}

	moved, halves, err := e.deps.Probe()
	e.mu.Lock()
	e.probes++
	e.lastProbe = e.deps.Now()
	e.mu.Unlock()
	if err != nil {
		// A failed probe must not silence the cycle: fall back to rebuilding, which has
		// its own error handling and keeps the last good page up.
		slog.Warn("probe failed", "reason", err.Error())
		e.rebuild("refresco", "el sondeo ha fallado")
		return true
	}

	if !moved && len(live) == 0 && decision.Kind != schedule.Rebuild {
		slog.Debug("nothing moved")
		return false
	}

	cause := "mercado"
	switch {
	case len(live) > 0:
		cause = "partido"
	case contains(halves, "events"):
		// A transfer in the log is somebody else acting on our squad: a sale we did not
		// make lands here, not in a write path.
		cause = "traspaso"
	}
	e.rebuild(cause, decision.Why)
	return true
}

func (e *Engine) rebuild(cause, why string) {
	slog.Info("rebuilding", "cause", cause, "why", why)
	if err := e.deps.Rebuild(cause); err != nil {
		slog.Error("rebuild failed", "cause", cause, "reason", err.Error())
		return
	}
	e.mu.Lock()
	e.rebuilds++
	if cause == "partido" {
		e.lastLive = e.deps.Now()
	}
	e.mu.Unlock()
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func startsWithAny(text string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if len(text) >= len(prefix) && text[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}
