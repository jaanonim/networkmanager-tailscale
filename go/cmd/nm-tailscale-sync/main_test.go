package main

import (
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
	"tailscale.com/cmd/nm-tailscale/core"
)

func TestCandidate(t *testing.T) {
	s := settings{
		"connection": {"uuid": dbus.MakeVariant("test-uuid"), "timestamp": dbus.MakeVariant(uint64(42))},
		"vpn": {"service-type": dbus.MakeVariant(core.Service), "data": dbus.MakeVariant(map[string]string{core.ProfileKey: "test1"})},
	}
	v, ok := candidate("/org/freedesktop/NetworkManager/Settings/1", s)
	if !ok || v.ProfileID != "test1" || v.UUID != "test-uuid" || v.LastUsed != 42 {
		t.Fatal(v, ok)
	}
	s["vpn"]["service-type"] = dbus.MakeVariant("org.freedesktop.NetworkManager.openvpn")
	if _, ok := candidate("/test", s); ok {
		t.Fatal("matched an unrelated VPN")
	}
	s["vpn"]["service-type"] = dbus.MakeVariant(core.Service)
	s["vpn"]["data"] = dbus.MakeVariant(map[string]string{core.ProfileKey: "../test"})
	if _, ok := candidate("/test", s); ok {
		t.Fatal("matched an invalid profile")
	}
}

func TestRejectedByNM(t *testing.T) {
	if !rejectedByNM(dbus.NewError(nm+".UnknownConnection", nil)) {
		t.Fatal("missed explicit NM rejection")
	}
	if rejectedByNM(dbus.NewError("org.freedesktop.DBus.Error.NoReply", nil)) || rejectedByNM(errors.New("timeout")) {
		t.Fatal("treated an ambiguous error as a rejection")
	}
}

func TestRelevantNMEvent(t *testing.T) {
	for _, tc := range []struct {
		s *dbus.Signal
		want bool
	}{
		{nil, false},
		{&dbus.Signal{Name: props + ".PropertiesChanged", Path: managerPath,
			Body: []any{nm, map[string]dbus.Variant{"PrimaryConnection": dbus.MakeVariant(dbus.ObjectPath("/test"))}, []string{}}}, true},
		{&dbus.Signal{Name: props + ".PropertiesChanged", Path: managerPath,
			Body: []any{nm, map[string]dbus.Variant{"Connectivity": dbus.MakeVariant(uint32(4))}, []string{}}}, false},
		{&dbus.Signal{Name: props + ".PropertiesChanged", Path: managerPath,
			Body: []any{nm, map[string]dbus.Variant{}, []string{"ActiveConnections"}}}, true},
		{&dbus.Signal{Name: nm + ".Settings.NewConnection"}, true},
		{&dbus.Signal{Name: nm + ".Settings.Connection.Updated"}, true},
		{&dbus.Signal{Name: activeIface + ".StateChanged"}, true},
		{&dbus.Signal{Name: dbusIface + ".NameOwnerChanged", Body: []any{nm, "", ":1.42"}}, true},
		{&dbus.Signal{Name: dbusIface + ".NameOwnerChanged", Body: []any{"unrelated", "", ":1.42"}}, false},
		{&dbus.Signal{Name: vpnIface + ".StateChanged", Path: vpnPath, Body: []any{uint32(6)}}, true},
		{&dbus.Signal{Name: vpnIface + ".StateChanged", Path: vpnPath, Body: []any{uint32(4)}}, false},
	} {
		if got := relevantNMEvent(tc.s); got != tc.want {
			t.Fatalf("signal %+v: got %v, want %v", tc.s, got, tc.want)
		}
	}
}
