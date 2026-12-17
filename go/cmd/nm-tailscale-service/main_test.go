package main

import (
	"encoding/xml"
	"github.com/godbus/dbus/v5"
	"tailscale.com/cmd/nm-tailscale/core"
	"testing"
)

func TestProfileID(t *testing.T) {
	c := settings{"vpn": {"service-type": dbus.MakeVariant(core.Service), "data": dbus.MakeVariant(map[string]string{core.ProfileKey: "ab12"})}}
	id, e := profileID(c)
	if e != nil || id != "ab12" {
		t.Fatal(id, e)
	}
	c["vpn"]["data"] = dbus.MakeVariant(map[string]string{core.ProfileKey: "--reset"})
	if _, e = profileID(c); e == nil {
		t.Fatal("accepted invalid id")
	}
	if _, e = profileID(nil); e == nil {
		t.Fatal("accepted absent setting")
	}
}
func TestOwner(t *testing.T) {
	p := plugin{owner: ":1.12"}
	if p.authorize(":1.12") != nil || p.authorize(":1.13") == nil || p.authorize("") == nil {
		t.Fatal("invalid authorization")
	}
}
func TestIntrospectionXML(t *testing.T) {
	s, e := introspection{}.Introspect()
	if e != nil {
		t.Fatal(e)
	}
	var doc struct{ XMLName xml.Name }
	if e := xml.Unmarshal([]byte(s), &doc); e != nil || doc.XMLName.Local != "node" {
		t.Fatal(e)
	}
}
