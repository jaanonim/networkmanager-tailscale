// nm-tailscale-sync mirrors an already-running Tailscale profile into NetworkManager.
// It runs independently of the on-demand VPN service and never starts Tailscale.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"tailscale.com/cmd/nm-tailscale/core"
	"tailscale.com/cmd/nm-tailscale/tsclient"
)

const (
	nm           = "org.freedesktop.NetworkManager"
	managerPath  = "/org/freedesktop/NetworkManager"
	settingsPath = managerPath + "/Settings"
	activeIface  = nm + ".Connection.Active"
	props        = "org.freedesktop.DBus.Properties"
)

type settings map[string]map[string]dbus.Variant

func getProperty(ctx context.Context, obj dbus.BusObject, iface, name string) (v dbus.Variant, err error) {
	err = obj.CallWithContext(ctx, props+".Get", 0, iface, name).Store(&v)
	return
}

func readSettings(ctx context.Context, bus *dbus.Conn, path dbus.ObjectPath) (s settings, err error) {
	err = bus.Object(nm, path).CallWithContext(ctx, nm+".Settings.Connection.GetSettings", 0).Store(&s)
	return
}

func isTailscale(s settings) bool {
	service, ok := s["vpn"]["service-type"].Value().(string)
	return ok && service == core.Service
}

func candidate(path dbus.ObjectPath, s settings) (core.SavedVPN, bool) {
	if !isTailscale(s) {
		return core.SavedVPN{}, false
	}
	data, ok := s["vpn"]["data"].Value().(map[string]string)
	uuid, _ := s["connection"]["uuid"].Value().(string)
	stamp, _ := s["connection"]["timestamp"].Value().(uint64)
	if !ok || !core.ValidID(data[core.ProfileKey]) || uuid == "" {
		return core.SavedVPN{}, false
	}
	return core.SavedVPN{Path: string(path), UUID: uuid, ProfileID: data[core.ProfileKey], LastUsed: stamp}, true
}

func hasActiveVPN(ctx context.Context, bus *dbus.Conn) (busy, activated bool, err error) {
	v, err := getProperty(ctx, bus.Object(nm, managerPath), nm, "ActiveConnections")
	if err != nil {
		return false, false, err
	}
	paths, ok := v.Value().([]dbus.ObjectPath)
	if !ok {
		return false, false, errors.New("invalid NetworkManager active connection list")
	}
	for _, path := range paths {
		var p map[string]dbus.Variant
		if err := bus.Object(nm, path).CallWithContext(ctx, props+".GetAll", 0, activeIface).Store(&p); err != nil {
			return false, false, err
		}
		vpn, ok := p["Vpn"].Value().(bool)
		if !ok {
			return false, false, errors.New("invalid active connection type")
		}
		if !vpn {
			continue
		}
		state, ok := p["State"].Value().(uint32)
		if !ok {
			return false, false, errors.New("invalid active VPN state")
		}
		if state == 4 { // NM_ACTIVE_CONNECTION_STATE_DEACTIVATED
			continue
		}
		conn, ok := p["Connection"].Value().(dbus.ObjectPath)
		if !ok || conn == "/" {
			return false, false, errors.New("missing active VPN settings")
		}
		s, err := readSettings(ctx, bus, conn)
		if err != nil {
			return false, false, err // fail closed; an activation might be in progress
		}
		if isTailscale(s) {
			return true, state == 2, nil
		}
	}
	return false, false, nil
}

func savedVPNs(ctx context.Context, bus *dbus.Conn) ([]core.SavedVPN, error) {
	var paths []dbus.ObjectPath
	if err := bus.Object(nm, settingsPath).CallWithContext(ctx, nm+".Settings.ListConnections", 0).Store(&paths); err != nil {
		return nil, err
	}
	out := make([]core.SavedVPN, 0, len(paths))
	for _, path := range paths {
		s, err := readSettings(ctx, bus, path)
		if err != nil {
			return nil, err
		}
		if v, ok := candidate(path, s); ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// A definitive NM method rejection has not started an activation. Transport
// errors are ambiguous, so retain the adopt-only marker in that case.
func rejectedByNM(err error) bool {
	var e dbus.Error
	if errors.As(err, &e) {
		return strings.HasPrefix(e.Name, nm+".")
	}
	var ep *dbus.Error
	return errors.As(err, &ep) && ep != nil && strings.HasPrefix(ep.Name, nm+".")
}

// Prevent an NM activation failure from immediately generating another
// automatic activation via its own StateChanged/ActiveConnections signals.
// The cooldown itself never wakes the service.
type adoptionAttempt struct {
	uuid string
	at   time.Time
}

func (a *adoptionAttempt) reconcile(ctx context.Context, bus *dbus.Conn, backend core.Backend) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s, err := backend.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !core.MatchesRunning(s, s.Current) {
		*a = adoptionAttempt{}
		return nil
	}
	busy, activated, err := hasActiveVPN(ctx, bus)
	if activated {
		*a = adoptionAttempt{}
	}
	if err != nil || busy {
		return err
	}
	// Check NM before locking: the active VPN holds the lock for its whole
	// lifetime, and must not create spurious retry work.
	lock, err := core.AcquireOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	busy, activated, err = hasActiveVPN(ctx, bus)
	if activated {
		*a = adoptionAttempt{}
	}
	if err != nil || busy {
		return err
	}
	manager := bus.Object(nm, managerPath)
	base, err := getProperty(ctx, manager, nm, "PrimaryConnection")
	if err != nil {
		return err
	}
	if p, ok := base.Value().(dbus.ObjectPath); !ok || p == "/" {
		return nil // NM needs an active base connection for a VPN
	}
	saved, err := savedVPNs(ctx, bus)
	if err != nil {
		return err
	}
	target, ok := core.AdoptionTarget(s, saved, false)
	if !ok {
		return nil // user has not saved this profile in NetworkManager
	}
	if a.uuid == target.UUID && time.Since(a.at) < 30*time.Second {
		return nil
	}
	// Recheck after the NM reads; never request activation on a stale snapshot.
	s, err = backend.Snapshot(ctx)
	if err != nil || !core.MatchesRunning(s, target.ProfileID) {
		return err
	}
	if err := core.MarkAdoption(target.ProfileID); err != nil {
		return err
	}
	// Connect must take the same operation lock. Release it before calling NM.
	if err := lock.Close(); err != nil {
		return err
	}
	var active dbus.ObjectPath
	err = manager.CallWithContext(ctx, nm+".ActivateConnection", 0, dbus.ObjectPath(target.Path), dbus.ObjectPath("/"), dbus.ObjectPath("/")).Store(&active)
	if err != nil {
		if rejectedByNM(err) {
			if l, e := core.AcquireOperation(); e == nil {
				_, _ = core.ConsumeAdoption(target.ProfileID)
				l.Close()
			}
		}
		return err
	}
	*a = adoptionAttempt{uuid: target.UUID, at: time.Now()}
	log.Print("requested adoption of an already-running Tailscale profile")
	return nil
}

func run(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root under systemd")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer bus.Close()

	// Register before the first snapshot: notifications arriving during
	// initial reconciliation must trigger a subsequent pass.
	signals := make(chan *dbus.Signal, 64)
	bus.Signal(signals)
	defer bus.RemoveSignal(signals)
	if err := subscribeNM(ctx, bus); err != nil {
		return err
	}
	backend := tsclient.New()
	changes := mergeEvents(ctx, bus.Context(), backend.Events(ctx), signals)
	var attempt adoptionAttempt
	failed := false
	err = core.ReconcileOnChanges(ctx, changes, 150*time.Millisecond, time.Second, 5, func(ctx context.Context) error {
		err := attempt.reconcile(ctx, bus, backend)
		if err != nil && !failed && ctx.Err() == nil {
			// No raw LocalAPI/NM errors: they may contain sensitive settings.
			log.Print("waiting for Tailscale and NetworkManager state synchronization")
		}
		failed = err != nil
		return err
	})
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal("Tailscale synchronization service stopped")
	}
}
