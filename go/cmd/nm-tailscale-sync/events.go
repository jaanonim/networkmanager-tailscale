package main

import (
	"context"

	"github.com/godbus/dbus/v5"
	"tailscale.com/cmd/nm-tailscale/core"
)

const (
	dbusIface = "org.freedesktop.DBus"
	vpnIface = nm + ".VPN.Plugin"
	vpnPath = managerPath + "/VPN/Plugin"
)

func subscribeNM(ctx context.Context, bus *dbus.Conn) error {
	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(nm), dbus.WithMatchInterface(props), dbus.WithMatchMember("PropertiesChanged"),
			dbus.WithMatchObjectPath(managerPath), dbus.WithMatchArg(0, nm)},
		{dbus.WithMatchSender(nm), dbus.WithMatchInterface(activeIface), dbus.WithMatchMember("StateChanged")},
		{dbus.WithMatchSender(nm), dbus.WithMatchInterface(nm + ".Settings"), dbus.WithMatchObjectPath(settingsPath)},
		{dbus.WithMatchSender(nm), dbus.WithMatchInterface(nm + ".Settings.Connection")},
		{dbus.WithMatchSender(dbusIface), dbus.WithMatchInterface(dbusIface), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, nm)},
		{dbus.WithMatchSender(dbusIface), dbus.WithMatchInterface(dbusIface), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, core.Service)},
		{dbus.WithMatchSender(core.Service), dbus.WithMatchInterface(vpnIface), dbus.WithMatchMember("StateChanged"), dbus.WithMatchObjectPath(vpnPath)},
	}
	for _, match := range matches {
		if err := bus.AddMatchSignalContext(ctx, match...); err != nil {
			return err
		}
	}
	return nil
}

func relevantNMEvent(s *dbus.Signal) bool {
	if s == nil {
		return false
	}
	switch s.Name {
	case props + ".PropertiesChanged":
		if s.Path != managerPath || len(s.Body) != 3 || s.Body[0] != nm {
			return false
		}
		changed, ok := s.Body[1].(map[string]dbus.Variant)
		invalidated, invOK := s.Body[2].([]string)
		if !ok || !invOK {
			return false
		}
		for _, k := range []string{"ActiveConnections", "PrimaryConnection", "State", "Startup"} {
			if _, ok := changed[k]; ok {
				return true
			}
			for _, name := range invalidated {
				if name == k {
					return true
				}
			}
		}
		return false
	case activeIface + ".StateChanged",
		nm + ".Settings.NewConnection", nm + ".Settings.ConnectionRemoved",
		nm + ".Settings.Connection.Updated", nm + ".Settings.Connection.Removed":
		return true
	case dbusIface + ".NameOwnerChanged":
		if len(s.Body) != 3 {
			return false
		}
		// NM restart/appearance, or the VPN service disappearing after it
		// releases the operation lock (including an unexpected exit).
		return s.Body[0] == nm || (s.Body[0] == core.Service && s.Body[2] == "")
	case vpnIface + ".StateChanged":
		return s.Path == vpnPath && len(s.Body) == 1 && s.Body[0] == uint32(6)
	}
	return false
}

// Only one pending hint is needed: reconciliation reads authoritative state.
// A closed producer or disconnected system bus terminates the worker, so
// systemd can reconnect and obtain fresh initial state.
func mergeEvents(ctx, busCtx context.Context, ipnEvents <-chan struct{}, signals <-chan *dbus.Signal) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-busCtx.Done():
				return
			case _, ok := <-ipnEvents:
				if !ok {
					return
				}
			case s, ok := <-signals:
				if !ok {
					return
				}
				if !relevantNMEvent(s) {
					continue
				}
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}
