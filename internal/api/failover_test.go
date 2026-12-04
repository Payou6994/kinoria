package api

import (
	"errors"
	"testing"

	"kinoria/internal/source"
)

// fakeSources plays the failover loop against scripted sources (ticket #161: the loop had no tests).
type fakeSources struct {
	order    []int64         // sources in preference order; current is order[pos]
	pos      int             // current source
	busy     map[int64]bool  // reservation refused, connections all taken
	refuse   map[int64]bool  // reservation refused by the account's own limit (not busy)
	serveErr map[int64]error // error returned by serve
	sent     map[int64]bool  // serve wrote the response before failing
	leased   map[int64]int   // reservations taken
	released map[int64]int   // reservations given back
	played   []int64         // sources whose stream was served
	wrote    bool
}

func (f *fakeSources) steps() failoverSteps {
	return failoverSteps{
		prepare: func() (int64, func() error, error) {
			sid := f.order[f.pos]
			return sid, func() error {
				f.played = append(f.played, sid)
				if f.sent[sid] {
					f.wrote = true
				}
				return f.serveErr[sid]
			}, nil
		},
		lease: func(sid int64) (func(), string, bool) {
			if f.busy[sid] {
				return nil, "occupée", true
			}
			if f.refuse[sid] {
				return nil, "limite du compte", false
			}
			f.leased[sid]++
			return func() { f.released[sid]++ }, "", false
		},
		next: func(tried map[int64]bool) bool {
			for i, sid := range f.order {
				if !tried[sid] {
					f.pos = i
					return true
				}
			}
			return false
		},
		started: func() bool { return f.wrote },
	}
}

func newFake(order ...int64) *fakeSources {
	return &fakeSources{order: order, busy: map[int64]bool{}, refuse: map[int64]bool{}, serveErr: map[int64]error{},
		sent: map[int64]bool{}, leased: map[int64]int{}, released: map[int64]int{}}
}

func TestFailoverBusyReservation(t *testing.T) {
	f := newFake(1, 2)
	f.busy[1] = true
	refused, err := runFailover(f.steps())
	if refused != "" || err != nil || len(f.played) != 1 || f.played[0] != 2 {
		t.Fatalf("busy source 1: refused %q, err %v, played %v", refused, err, f.played)
	}
	if f.leased[2] != 1 || f.released[2] != 1 {
		t.Fatalf("reservation of source 2: %d taken, %d given back", f.leased[2], f.released[2])
	}
}

func TestFailoverProviderRefusesBeforeSending(t *testing.T) {
	f := newFake(1, 2)
	f.serveErr[1] = source.ErrBusy
	if _, err := runFailover(f.steps()); err != nil || len(f.played) != 2 || f.played[1] != 2 {
		t.Fatalf("refused stream: err %v, played %v", err, f.played)
	}
	if f.released[1] != 1 {
		t.Fatal("source 1's reservation not given back")
	}
}

// Once the response has begun, a cut is not handed over (the player would receive two files glued together).
func TestFailoverNotAfterSending(t *testing.T) {
	f := newFake(1, 2)
	f.serveErr[1] = source.ErrBusy
	f.sent[1] = true
	if _, err := runFailover(f.steps()); !errors.Is(err, source.ErrBusy) || len(f.played) != 1 {
		t.Fatalf("after sending: err %v, played %v", err, f.played)
	}
}

// The account's own limit is not a busy source: no other source is tried, the message is returned.
func TestFailoverAccountLimit(t *testing.T) {
	f := newFake(1, 2)
	f.refuse[1] = true
	if refused, _ := runFailover(f.steps()); refused != "limite du compte" || len(f.played) != 0 {
		t.Fatalf("account limit: refused %q, played %v", refused, f.played)
	}
}

func TestFailoverEverySourceBusy(t *testing.T) {
	f := newFake(1, 2)
	f.busy[1], f.busy[2] = true, true
	if refused, err := runFailover(f.steps()); refused != "occupée" || err != nil {
		t.Fatalf("all busy: refused %q, err %v", refused, err)
	}
}

// A panic while serving still gives the reservation back (it blocked the connection until restart).
func TestFailoverReleaseOnPanic(t *testing.T) {
	f := newFake(1)
	steps := f.steps()
	steps.prepare = func() (int64, func() error, error) {
		return 1, func() error { panic("boom") }, nil
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = runFailover(steps)
	}()
	if f.leased[1] != 1 || f.released[1] != 1 {
		t.Fatalf("after a panic: %d taken, %d given back", f.leased[1], f.released[1])
	}
}
