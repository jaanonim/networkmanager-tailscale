// Package tsclient adapts the official Tailscale Go LocalAPI client.
package tsclient

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/cmd/nm-tailscale/core"
	"tailscale.com/ipn"
)

type Client struct{ local.Client }

func New() *Client { return &Client{Client: local.Client{UseSocketOnly: true}} }
func (c *Client) Profiles(ctx context.Context) ([]core.Profile, error) {
	current, all, err := c.ProfileStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]core.Profile, 0, len(all))
	for _, p := range all {
		id := string(p.ID)
		if !core.ValidID(id) {
			continue
		}
		name := p.NetworkProfile.DisplayName
		if name == "" {
			name = p.NetworkProfile.DomainName
		}
		if name == "" {
			name = p.NetworkProfile.MagicDNSName
		}
		if name == "" {
			name = p.Name
		}
		out = append(out, core.Profile{ID: id, Tailnet: name, Account: p.UserProfile.LoginName, Selected: p.ID == current.ID})
	}
	return out, nil
}
func (c *Client) Snapshot(ctx context.Context) (core.Snapshot, error) {
	current, _, e := c.ProfileStatus(ctx)
	if e != nil {
		return core.Snapshot{}, e
	}
	status, e := c.StatusWithoutPeers(ctx)
	if e != nil {
		return core.Snapshot{}, e
	}
	prefs, e := c.GetPrefs(ctx)
	if e != nil {
		return core.Snapshot{}, e
	}
	after, _, e := c.ProfileStatus(ctx)
	if e != nil {
		return core.Snapshot{}, e
	}
	if current.ID != after.ID {
		return core.Snapshot{}, errors.New("profile changed during status read")
	}
	return core.Snapshot{Current: string(current.ID), State: status.BackendState, WantRunning: prefs.WantRunning}, nil
}
func (c *Client) Switch(ctx context.Context, id string) error {
	return c.SwitchProfile(ctx, ipn.ProfileID(id))
}
func (c *Client) SetRunning(ctx context.Context, run bool) error {
	_, e := c.EditPrefs(ctx, &ipn.MaskedPrefs{Prefs: ipn.Prefs{WantRunning: run}, WantRunningSet: true})
	return e
}
func (c *Client) Gateway(ctx context.Context) (netip.Addr, error) {
	p, e := c.GetPrefs(ctx)
	if e != nil {
		return netip.Addr{}, e
	}
	raw := p.ControlURL
	if raw == "" {
		raw = ipn.DefaultControlURL
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return netip.Addr{}, errors.New("invalid control URL")
	}
	if a, e := netip.ParseAddr(u.Hostname()); e == nil {
		_, e = core.GatewayValue(a)
		return a, e
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", strings.TrimSuffix(u.Hostname(), "."))
	if e != nil {
		return netip.Addr{}, e
	}
	// Prefer IPv4 where available, then IPv6. NM requires a real external gateway.
	for _, v4 := range []bool{true, false} {
		for _, a := range ips {
			a = a.Unmap()
			if a.Is4() != v4 {
				continue
			}
			if _, e = core.GatewayValue(a); e == nil {
				return a, nil
			}
		}
	}
	return netip.Addr{}, errors.New("no usable control-plane address")
}
// State and preference changes can affect profile identity or WantRunning.
// Ignore peer, traffic, engine and other unrelated notifications. Even a
// prefs update with unchanged WantRunning can mean a profile switch.
func isStateEvent(n ipn.Notify) bool {
	return n.State != nil || n.Prefs != nil || n.ErrMessage != nil
}

func (c *Client) Events(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	go func() {
		defer close(ch)
		notify := func() {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		delay := time.Second
		for ctx.Err() == nil {
			// Request a fresh initial state on every subscription. Suppress
			// large netmap payloads and private keys on older daemons.
			w, err := c.WatchIPNBus(ctx, ipn.NotifyInitialState|ipn.NotifyInitialPrefs|ipn.NotifyNoPrivateKeys|ipn.NotifyNoNetMap)
			if err == nil {
				for {
					n, err := w.Next()
					if err != nil {
						break
					}
					delay = time.Second
					if isStateEvent(n) {
						notify()
					}
				}
				w.Close()
				if ctx.Err() == nil {
					notify() // State may have changed during daemon shutdown.
				}
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			delay = min(2*delay, 30*time.Second)
		}
	}()
	return ch
}

var _ core.Backend = (*Client)(nil)
