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
