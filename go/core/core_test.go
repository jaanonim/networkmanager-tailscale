package core

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"
)

type fake struct {
	mu                   sync.Mutex
	s                    Snapshot
	profiles             []Profile
	addr                 netip.Addr
	events               chan struct{}
	switches, ups, downs int
	hold                 bool
	switchErr, downErr   error
}

func newFake() *fake {
	return &fake{s: Snapshot{"other", "Stopped", false}, profiles: []Profile{{ID: "target"}, {ID: "other"}}, addr: netip.MustParseAddr("192.0.2.10"), events: make(chan struct{}, 1)}
}
func (f *fake) Profiles(context.Context) ([]Profile, error) { return f.profiles, nil }
func (f *fake) Snapshot(context.Context) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s, nil
}
func (f *fake) Switch(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.switches++
	if f.switchErr != nil {
		return f.switchErr
	}
	f.s.Current = id
	return nil
}
func (f *fake) SetRunning(_ context.Context, run bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if run {
		f.ups++
		f.s.WantRunning = true
		if !f.hold && f.s.State != "NeedsLogin" && f.s.State != "NeedsMachineAuth" {
			f.s.State = "Running"
		}
	} else {
		f.downs++
		if f.downErr != nil {
			return f.downErr
		}
		f.s.WantRunning = false
		f.s.State = "Stopped"
	}
	return nil
}
func (f *fake) Gateway(context.Context) (netip.Addr, error) { return f.addr, nil }
func (f *fake) Events(context.Context) <-chan struct{}      { return f.events }
func (f *fake) external(s Snapshot) {
	f.mu.Lock()
	f.s = s
	f.mu.Unlock()
	select {
	case f.events <- struct{}{}:
	default:
	}
}
func opts() Options {
	return Options{Activation: 90 * time.Millisecond, Retry: 5 * time.Millisecond, Request: 20 * time.Millisecond, Cleanup: 20 * time.Millisecond, MaxMisses: 3}
}
func TestValidIDs(t *testing.T) {
	for _, id := range []string{"", "--reset", "remove", "a/b", "foo\n", "a b"} {
		if ValidID(id) {
			t.Errorf("accepted %q", id)
		}
	}
	for _, id := range []string{"abc123", "a-1", "b_2.3"} {
		if !ValidID(id) {
			t.Errorf("rejected %q", id)
		}
	}
}
func TestGateway(t *testing.T) {
	v, e := GatewayValue(netip.MustParseAddr("192.0.2.10"))
	if e != nil || v != binary.NativeEndian.Uint32([]byte{192, 0, 2, 10}) {
		t.Fatalf("IPv4: %v %v", v, e)
	}
	v, e = GatewayValue(netip.MustParseAddr("2001:db8::1"))
	if e != nil || len(v.([]byte)) != 16 {
		t.Fatal(v, e)
	}
	if _, e = GatewayValue(netip.MustParseAddr("0.0.0.0")); e == nil {
		t.Fatal("accepted invalid gateway")
	}
}
func TestConnectAndDisconnect(t *testing.T) {
	f := newFake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	e := Run(ctx, f, "target", opts(), func(a netip.Addr) error {
		called = true
		if a != f.addr {
			t.Fatal(a)
		}
		cancel()
		return nil
	})
	if !called || !errors.Is(e, context.Canceled) || f.switches != 1 || f.ups != 1 || f.downs != 1 {
		t.Fatalf("%v: called %v, switch/up/down %d/%d/%d", e, called, f.switches, f.ups, f.downs)
	}
}
func TestAlreadyRunning(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"target", "Running", true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := Run(ctx, f, "target", opts(), func(netip.Addr) error { cancel(); return nil })
	if !errors.Is(e, context.Canceled) || f.switches != 0 || f.ups != 0 || f.downs != 1 {
		t.Fatal(e, f.switches, f.ups, f.downs)
	}
}
func TestUnknownProfile(t *testing.T) {
	f := newFake()
	e := Run(context.Background(), f, "missing", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if !errors.Is(e, ErrMissing) || f.switches+f.ups+f.downs != 0 {
		t.Fatal(e)
	}
}
func TestExternalSwitch(t *testing.T) {
	f := newFake()
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { f.external(Snapshot{"other", "Running", true}); return nil })
	if !errors.Is(e, ErrExternal) || f.downs != 0 {
		t.Fatal(e, f.downs)
	}
}
func TestExternalDown(t *testing.T) {
	f := newFake()
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { f.external(Snapshot{"target", "Stopped", false}); return nil })
	if !errors.Is(e, ErrExternal) || f.downs != 0 {
		t.Fatal(e, f.downs)
	}
}
func TestLoginRequired(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"target", "NeedsLogin", false}
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if !errors.Is(e, ErrLogin) || f.downs != 1 {
		t.Fatal(e, f.downs)
	}
}
func TestMachineApproval(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"target", "NeedsMachineAuth", true}
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if !errors.Is(e, ErrLogin) || f.downs != 1 {
		t.Fatal(e, f.downs)
	}
}
func TestActivationTimeout(t *testing.T) {
	f := newFake()
	f.hold = true
	f.s.State = "Starting"
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if !errors.Is(e, ErrTimeout) || f.downs != 1 {
		t.Fatal(e, f.downs)
	}
}
func TestFailedSwitchDoesNotStopOldProfile(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"other", "Running", true}
	f.switchErr = errors.New("switch failed")
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if !errors.Is(e, f.switchErr) || f.downs != 0 {
		t.Fatal(e, f.downs)
	}
}
func TestCleanupFailureReported(t *testing.T) {
	f := newFake()
	f.downErr = errors.New("down failed")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := Run(ctx, f, "target", opts(), func(netip.Addr) error { cancel(); return nil })
	if !errors.Is(e, context.Canceled) || !errors.Is(e, f.downErr) {
		t.Fatal(e)
	}
}
func TestInvalidGatewayCleanup(t *testing.T) {
	f := newFake()
	f.addr = netip.Addr{}
	e := Run(context.Background(), f, "target", opts(), func(netip.Addr) error { t.Fatal("unexpected ready"); return nil })
	if e == nil || f.downs != 1 {
		t.Fatal(e, f.downs)
	}
}
