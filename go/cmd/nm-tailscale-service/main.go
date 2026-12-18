// nm-tailscale-service implements NetworkManager's VPN D-Bus service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"tailscale.com/cmd/nm-tailscale/core"
	"tailscale.com/cmd/nm-tailscale/tsclient"
)

const iface = "org.freedesktop.NetworkManager.VPN.Plugin"
const path = dbus.ObjectPath("/org/freedesktop/NetworkManager/VPN/Plugin")
const nm = "org.freedesktop.NetworkManager"
const propsIface = "org.freedesktop.DBus.Properties"
const (
	initState uint32 = 1
	starting  uint32 = 3
	started   uint32 = 4
	stopping  uint32 = 5
	stopped   uint32 = 6
)

type dict = map[string]dbus.Variant
type settings = map[string]map[string]dbus.Variant

type plugin struct {
	mu       sync.Mutex
	bus      *dbus.Conn
	backend  core.Backend
	state    uint32
	active   *session
	shutting bool
	owner    string
}
type session struct {
	cancel    context.CancelCauseFunc
	done      chan struct{}
	lock      *os.File
	adoptOnly bool
}

func errVPN(name, description string) *dbus.Error {
	return dbus.NewError("org.freedesktop.NetworkManager.VPN.Error."+name, []any{description})
}
func (p *plugin) authorize(sender dbus.Sender) *dbus.Error {
	// Pin the unique NetworkManager owner at startup. Never trust a profile's
	// caller-provided identity or a well-known name supplied by the caller.
	if string(sender) != p.owner || p.owner == "" {
		return dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"NetworkManager only"})
	}
	return nil
}
func profileID(c settings) (string, *dbus.Error) {
	vpn := c["vpn"]
	service, ok := vpn["service-type"].Value().(string)
	if !ok || service != core.Service {
		return "", errVPN("BadArguments", "Invalid VPN service type")
	}
	data, ok := vpn["data"].Value().(map[string]string)
	if !ok || !core.ValidID(data[core.ProfileKey]) {
		return "", errVPN("BadArguments", "A saved Tailscale profile ID is required")
	}
	return data[core.ProfileKey], nil
}
func (p *plugin) emit(name string, args ...any) error {
	return p.bus.Emit(path, iface+"."+name, args...)
}

// All state transitions and their signals are serialized under mu.
func (p *plugin) setStateLocked(s uint32) {
	if p.state == s {
		return
	}
	p.state = s
	if e := p.emit("StateChanged", s); e != nil {
		log.Print("could not emit VPN state")
	}
	_ = p.bus.Emit(path, propsIface+".PropertiesChanged", iface, dict{"State": dbus.MakeVariant(s)}, []string{})
}
func (p *plugin) Connect(sender dbus.Sender, c settings) *dbus.Error {
	if e := p.authorize(sender); e != nil {
		return e
	}
	id, e := profileID(c)
	if e != nil {
		return e
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != nil || p.shutting {
		return errVPN("AlreadyStarted", "Disconnect the active Tailscale VPN first")
	}
	lock, lockErr := core.AcquireOperation()
	if lockErr != nil {
		return errVPN("AlreadyStarted", "A Tailscale VPN operation is in progress; retry shortly")
	}
	adoptOnly, markerErr := core.ConsumeAdoption(id)
	if markerErr != nil {
		lock.Close()
		return errVPN("LaunchFailed", "Cannot read Tailscale adoption request")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s := &session{cancel: cancel, done: make(chan struct{}), lock: lock, adoptOnly: adoptOnly}
	p.active = s
	p.setStateLocked(starting)
	go p.run(ctx, s, id)
	return nil
}
func (p *plugin) ConnectInteractive(sender dbus.Sender, c settings, _ dict) *dbus.Error {
	return p.Connect(sender, c)
}
func (p *plugin) NeedSecrets(sender dbus.Sender, c settings) (string, *dbus.Error) {
	if e := p.authorize(sender); e != nil {
		return "", e
	}
	_, e := profileID(c)
	return "", e
}
func (p *plugin) Disconnect(sender dbus.Sender) *dbus.Error {
	if e := p.authorize(sender); e != nil {
		return e
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	return nil
}
func (p *plugin) stopLocked() {
	if p.active != nil {
		p.setStateLocked(stopping)
		p.active.cancel(context.Canceled)
	}
}
func (p *plugin) NewSecrets(sender dbus.Sender, _ settings) *dbus.Error {
	if e := p.authorize(sender); e != nil {
		return e
	}
	return errVPN("WrongState", "No secrets requested; use Tailscale login")
}
func (p *plugin) SetConfig(sender dbus.Sender, _ dict) *dbus.Error {
	if e := p.authorize(sender); e != nil {
		return e
	}
	return errVPN("WrongState", "Tailscale manages its own IP configuration")
}
func (p *plugin) SetIp4Config(sender dbus.Sender, c dict) *dbus.Error { return p.SetConfig(sender, c) }
func (p *plugin) SetIp6Config(sender dbus.Sender, c dict) *dbus.Error { return p.SetConfig(sender, c) }
func (p *plugin) SetFailure(sender dbus.Sender, _ string) *dbus.Error { return p.Disconnect(sender) }
func (p *plugin) run(ctx context.Context, s *session, id string) {
	defer close(s.done)
	defer s.lock.Close()
	defer s.cancel(context.Canceled)
	e := core.Run(ctx, p.backend, id, core.Options{AdoptOnly: s.adoptOnly}, func(a netip.Addr) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.active != s || p.state != starting || ctx.Err() != nil {
			return context.Canceled
		}
		gateway, err := core.GatewayValue(a)
		if err != nil {
			return err
		}
		// Control-only VPN: do not hand NM ownership of tailscale0, DNS, addresses or routes.
		if err = p.emit("Config", dict{"gateway": dbus.MakeVariant(gateway), "has-ip4": dbus.MakeVariant(false), "has-ip6": dbus.MakeVariant(false)}); err != nil {
			return err
		}
		p.setStateLocked(started)
		return nil
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != s {
		return
	}
	// Do not log raw LocalAPI errors: they can contain sensitive URLs/preferences.
	if e != nil && e != context.Canceled && e != core.ErrExternal {
		failure := uint32(1)
		if errors.Is(e, core.ErrLogin) {
			failure = 0
			log.Print("Tailscale login or machine approval required")
		} else {
			log.Print("Tailscale activation/monitor/cleanup failed; inspect tailscale status locally")
		}
		_ = p.emit("Failure", failure)
	}
	// Release the operation lock before notifying subscribers of the
	// stopped state. An event-driven synchronizer can then adopt the
	// next running profile without relying on a periodic retry.
	s.lock.Close()
	p.active = nil
	p.setStateLocked(stopped)
}
func (p *plugin) shutdown() {
	p.mu.Lock()
	p.shutting = true
	s := p.active
	if s != nil {
		// Service/NetworkManager shutdown is not a user VPN disconnect.
		// Leave tailscaled running so the synchronizer can adopt it again.
		s.cancel(core.ErrServiceExit)
	}
	p.mu.Unlock()
	if s != nil {
		select {
		case <-s.done:
		case <-time.After(16 * time.Second):
			log.Print("timed out waiting for VPN cleanup")
		}
	}
}

type properties struct{ p *plugin }

func (v *properties) Get(sender dbus.Sender, i, n string) (dbus.Variant, *dbus.Error) {
	if e := v.p.authorize(sender); e != nil {
		return dbus.Variant{}, e
	}
	if i != iface || n != "State" {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{n})
	}
	v.p.mu.Lock()
	defer v.p.mu.Unlock()
	return dbus.MakeVariant(v.p.state), nil
}
func (v *properties) GetAll(sender dbus.Sender, i string) (dict, *dbus.Error) {
	if e := v.p.authorize(sender); e != nil {
		return nil, e
	}
	if i != iface {
		return dict{}, nil
	}
	v.p.mu.Lock()
	defer v.p.mu.Unlock()
	return dict{"State": dbus.MakeVariant(v.p.state)}, nil
}
func (v *properties) Set(sender dbus.Sender, i, n string, _ dbus.Variant) *dbus.Error {
	if e := v.p.authorize(sender); e != nil {
		return e
	}
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{n})
}

func serve() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root under NetworkManager")
	}
	bus, e := dbus.ConnectSystemBus()
	if e != nil {
		return e
	}
	defer bus.Close()
	// Watch ownership before reading the initial owner so a restart is not missed.
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	defer bus.RemoveSignal(signals)
	if e = bus.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, nm)); e != nil {
		return e
	}
	var owner string
	if e = bus.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, nm).Store(&owner); e != nil {
		return e
	}
	p := &plugin{bus: bus, backend: tsclient.New(), state: initState, owner: owner}
	defer p.shutdown()
	v := &properties{p: p}
	if e = bus.Export(p, path, iface); e != nil {
		return e
	}
	if e = bus.Export(v, path, propsIface); e != nil {
		return e
	}
	// The XML is implemented locally to avoid requiring an extra vendored subpackage.
	if e = bus.Export(introspection{}, path, "org.freedesktop.DBus.Introspectable"); e != nil {
		return e
	}
	reply, e := bus.RequestName(core.Service, dbus.NameFlagDoNotQueue)
	if e != nil {
		return e
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("service already running")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-bus.Context().Done():
			return errors.New("system bus disconnected")
		case sig, ok := <-signals:
			if !ok {
				return errors.New("system bus closed")
			}
			if sig == nil || sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) != 3 {
				continue
			}
			if sig.Body[0] == nm && sig.Body[1] == owner && sig.Body[2] != owner {
				return nil
			}
		}
	}
}
func main() {
	name := flag.String("bus-name", core.Service, "NetworkManager VPN service name")
	version := flag.Bool("version", false, "print version")
	flag.Parse()
	if *version {
		fmt.Println("nm-tailscale-service 0.3.0")
		return
	}
	if *name != core.Service || flag.NArg() != 0 {
		log.Fatal("invalid VPN service arguments")
	}
	if e := serve(); e != nil {
		log.Fatal("VPN service startup/connection failed: ", e)
	}
}
