package core

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestAdoptionTarget(t *testing.T) {
	saved := []SavedVPN{
		{Path: "/old", UUID: "old", ProfileID: "target", LastUsed: 1},
		{Path: "/other", UUID: "other", ProfileID: "other", LastUsed: 10},
		{Path: "/new", UUID: "new", ProfileID: "target", LastUsed: 2},
		{Path: "/tie", UUID: "aaa", ProfileID: "target", LastUsed: 2},
	}
	for _, tc := range []struct {
		name string
		s    Snapshot
		busy bool
		want string
	}{
		{"boot running", Snapshot{"target", "Running", true}, false, "/tie"},
		{"CLI switch", Snapshot{"other", "Running", true}, false, "/other"},
		{"CLI down", Snapshot{"target", "Stopped", false}, false, ""},
		{"stale running state", Snapshot{"target", "Running", false}, false, ""},
		{"starting", Snapshot{"target", "Starting", true}, false, ""},
		{"no saved match", Snapshot{"unknown", "Running", true}, false, ""},
		{"existing VPN", Snapshot{"target", "Running", true}, true, ""},
		{"unknown ID", Snapshot{"", "Running", true}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := AdoptionTarget(tc.s, saved, tc.busy)
			if got.Path != tc.want || ok != (tc.want != "") {
				t.Fatalf("got %+v (%v), want %q", got, ok, tc.want)
			}
		})
	}
}

func adoptOpts() Options {
	o := opts()
	o.AdoptOnly = true
	return o
}

func TestAdoptRunningWithoutChanges(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"target", "Running", true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := Run(ctx, f, "target", adoptOpts(), func(netip.Addr) error {
		cancel()
		return nil
	})
	if !errors.Is(e, context.Canceled) || f.switches != 0 || f.ups != 0 || f.downs != 1 {
		t.Fatal(e, f.switches, f.ups, f.downs)
	}
}

func TestAdoptStaleDoesNotStartOrSwitch(t *testing.T) {
	for _, s := range []Snapshot{{"target", "Stopped", false}, {"other", "Running", true}, {"target", "Starting", true}} {
		f := newFake()
		f.s = s
		e := Run(context.Background(), f, "target", adoptOpts(), func(netip.Addr) error {
			t.Fatal("unexpected ready")
			return nil
		})
		if !errors.Is(e, ErrAdoptStale) || f.switches+f.ups+f.downs != 0 {
			t.Fatalf("snapshot %+v: %v %d/%d/%d", s, e, f.switches, f.ups, f.downs)
		}
	}
}

func TestFailedAdoptionLeavesTunnelRunning(t *testing.T) {
	for _, badGateway := range []bool{false, true} {
		f := newFake()
		f.s = Snapshot{"target", "Running", true}
		if badGateway {
			f.addr = netip.Addr{}
		}
		e := Run(context.Background(), f, "target", adoptOpts(), func(netip.Addr) error {
			return errors.New("NM config failed")
		})
		if e == nil || f.switches+f.ups+f.downs != 0 || !f.s.WantRunning {
			t.Fatal(e, f.switches, f.ups, f.downs)
		}
	}
}

func TestAdoptExternalDownOrSwitch(t *testing.T) {
	for _, next := range []Snapshot{{"target", "Stopped", false}, {"other", "Running", true}} {
		f := newFake()
		f.s = Snapshot{"target", "Running", true}
		e := Run(context.Background(), f, "target", adoptOpts(), func(netip.Addr) error {
			f.external(next)
			return nil
		})
		if !errors.Is(e, ErrExternal) || f.switches+f.ups+f.downs != 0 {
			t.Fatal(e, f.switches, f.ups, f.downs)
		}
	}
}

func TestServiceExitPreservesRunningTunnel(t *testing.T) {
	for _, o := range []Options{opts(), adoptOpts()} {
		f := newFake()
		f.s = Snapshot{"target", "Running", true}
		ctx, cancel := context.WithCancelCause(context.Background())
		e := Run(ctx, f, "target", o, func(netip.Addr) error {
			cancel(ErrServiceExit)
			return nil
		})
		if !errors.Is(e, context.Canceled) || f.downs != 0 || !f.s.WantRunning {
			t.Fatal(e, f.downs)
		}
	}
}
