// Package core implements the VPN lifecycle independently of D-Bus and LocalAPI.
package core

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"time"
)

const Service = "org.freedesktop.NetworkManager.tailscale"
const ProfileKey = "profile-id"

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func ValidID(id string) bool { return id != "remove" && idPattern.MatchString(id) }

type Profile struct {
	ID       string `json:"id"`
	Tailnet  string `json:"tailnet"`
	Account  string `json:"account"`
	Selected bool   `json:"selected"`
}
type Snapshot struct {
	Current     string
	State       string
	WantRunning bool
}
type Backend interface {
	Profiles(context.Context) ([]Profile, error)
	Snapshot(context.Context) (Snapshot, error)
	Switch(context.Context, string) error
	SetRunning(context.Context, bool) error
	Gateway(context.Context) (netip.Addr, error)
	// Events must return promptly and close when ctx is cancelled. Events are hints,
	// not authoritative snapshots. Send an initial hint after each subscription,
	// and another if the stream disconnects. Reconnect until ctx is cancelled.
	Events(context.Context) <-chan struct{}
}

var ErrLogin = errors.New("Tailscale login or machine approval required")
var ErrExternal = errors.New("Tailscale changed outside NetworkManager")
var ErrMissing = errors.New("saved Tailscale profile does not exist")
var ErrTimeout = errors.New("Tailscale activation timed out")
var ErrAdoptStale = errors.New("Tailscale is no longer running for the requested profile")
var ErrServiceExit = errors.New("VPN service is stopping")

type Options struct {
	Activation, Retry, Request, Cleanup time.Duration
	MaxMisses                           int
	AdoptOnly                           bool
}

func (o Options) defaults() Options {
	if o.Activation <= 0 {
		o.Activation = 60 * time.Second
	}
	if o.Retry <= 0 {
		o.Retry = 2 * time.Second
	}
	if o.Request <= 0 {
		o.Request = 5 * time.Second
	}
	if o.Cleanup <= 0 {
		o.Cleanup = 10 * time.Second
	}
	if o.MaxMisses <= 0 {
		o.MaxMisses = 3
	}
	return o
}
func loginState(s string) bool { return s == "NeedsLogin" || s == "NeedsMachineAuth" }
func GatewayValue(a netip.Addr) (any, error) {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() {
		return nil, errors.New("invalid external gateway")
	}
	if a.Is4() {
		b := a.As4()
		return binary.NativeEndian.Uint32(b[:]), nil
	}
	b := a.As16()
	return append([]byte(nil), b[:]...), nil
}

// Run owns one activation until cancellation, external change, or failure.
// A different profile is never deliberately stopped during cleanup. LocalAPI
// has no compare-and-set operation: concurrent external writers are unsupported.
func Run(ctx context.Context, b Backend, id string, o Options, ready func(netip.Addr) error) (err error) {
	o = o.defaults()
	if !ValidID(id) {
		return ErrMissing
	}
	act, cancel := context.WithTimeout(ctx, o.Activation)
	defer cancel()
	touched := false
	external := false
	defer func() {
		if !touched || external || errors.Is(context.Cause(ctx), ErrServiceExit) {
			return
		}
		clean, done := context.WithTimeout(context.Background(), o.Cleanup)
		defer done()
		s, e := b.Snapshot(clean)
		if e == nil && s.Current == id && (s.WantRunning || s.State == "Running") {
			e = b.SetRunning(clean, false)
		}
		if e != nil {
			err = errors.Join(err, fmt.Errorf("cleanup failed: %w", e))
		}
	}()
	ps, e := b.Profiles(act)
	if e != nil {
		return e
	}
	found := false
	for _, p := range ps {
		if p.ID == id {
			found = true
			break
		}
	}
	if !found {
		return ErrMissing
	}
	s, e := b.Snapshot(act)
	if e != nil {
		return e
	}
	if act.Err() != nil {
		return act.Err()
	}
	if o.AdoptOnly && !MatchesRunning(s, id) {
		return ErrAdoptStale
	}
	if s.Current != id {
		touched = true
		if e = b.Switch(act, id); e != nil {
			return e
		}
	}
	s, e = b.Snapshot(act)
	if e != nil {
		return e
	}
	if s.Current != id {
		external = true
		return ErrExternal
	}
	if act.Err() != nil {
		return act.Err()
	}
	if o.AdoptOnly {
		if !MatchesRunning(s, id) {
			return ErrAdoptStale
		}
	} else {
		touched = true
		// Only the WantRunning bit is changed, not routes, DNS, exit nodes or auth.
		if !s.WantRunning {
			if e = b.SetRunning(act, true); e != nil {
				return e
			}
		}
	}
	events := b.Events(ctx)
	wait := func(c context.Context, retry time.Duration) error {
		var wake <-chan time.Time
		if retry > 0 {
			timer := time.NewTimer(retry)
			defer timer.Stop()
			wake = timer.C
		}
		select {
		case <-c.Done():
			return c.Err()
		case <-wake:
			return nil
		case _, ok := <-events:
			if !ok {
				if c.Err() != nil {
					return c.Err()
				}
				return ErrEventStreamClosed
			}
			return nil
		}
	}
	for {
		s, e = b.Snapshot(act)
		if e != nil {
			return e
		}
		if s.Current != id {
			external = true
			return ErrExternal
		}
		if o.AdoptOnly && !MatchesRunning(s, id) {
			return ErrAdoptStale
		}
		if loginState(s.State) {
			return ErrLogin
		}
		if !s.WantRunning {
			external = true
			return ErrExternal
		}
		if s.State == "Running" {
			break
		}
		if e = wait(act, 0); e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if act.Err() != nil {
				return ErrTimeout
			}
			return e
		}
	}
	a, e := b.Gateway(act)
	if e != nil {
		return e
	}
	if _, e = GatewayValue(a); e != nil {
		return e
	}
	// Recheck identity after DNS lookup, before publishing config.
	s, e = b.Snapshot(act)
	if e != nil {
		return e
	}
	if s.Current != id || !s.WantRunning {
		external = true
		return ErrExternal
	}
	if loginState(s.State) {
		return ErrLogin
	}
	if s.State != "Running" {
		return errors.New("Tailscale stopped during activation")
	}
	if act.Err() != nil {
		return act.Err()
	}
	if e = ready(a); e != nil {
		return e
	}
	// Adopted tunnels belong to NM only after reporting successful activation.
	// Never stop an externally started tunnel merely because adoption failed.
	touched = true
	cancel()
	misses := 0
	for {
		var retry time.Duration
		if misses > 0 {
			retry = o.Retry * time.Duration(misses)
		}
		if e = wait(ctx, retry); e != nil {
			return e
		}
		q, done := context.WithTimeout(ctx, o.Request)
		s, e = b.Snapshot(q)
		done()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e == nil {
			if s.Current != id || !s.WantRunning || s.State == "Stopped" {
				external = true
				return ErrExternal
			}
			if loginState(s.State) {
				return ErrLogin
			}
			if s.State == "Running" {
				misses = 0
				continue
			}
		}
		misses++
		if misses >= o.MaxMisses {
			// Uncertain state is not a request to stop an existing tunnel.
			external = true
			return errors.New("lost Tailscale connection")
		}
	}
}
