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
func (c *Client) Events(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	go func() {
		defer close(ch)
		for ctx.Err() == nil {
			w, e := c.WatchIPNBus(ctx, 0)
			if e == nil {
				for {
					_, e = w.Next()
					if e != nil {
						break
					}
					select {
					case ch <- struct{}{}:
					default:
					}
				}
				w.Close()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
	return ch
}

var _ core.Backend = (*Client)(nil)
