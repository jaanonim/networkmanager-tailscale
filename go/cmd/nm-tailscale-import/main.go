// nm-tailscale-import reads saved profiles as the invoking user and optionally
// creates per-user NM connections using nmcli (subject to normal polkit policy).
package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"time"
	"unicode"

	"tailscale.com/cmd/nm-tailscale/core"
	"tailscale.com/cmd/nm-tailscale/tsclient"
)

var nmcli = "nmcli" // Nix injects the absolute store path via -ldflags.
func uuid(user, id string) string { // Retain UUIDs from v0.2 (UUIDv5 URL namespace).
	ns := []byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	h.Write(ns)
	h.Write([]byte("nm-tailscale:" + user + ":" + id))
	b := h.Sum(nil)[:16]
	b[6] = (b[6] & 15) | 0x50
	b[8] = (b[8] & 63) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func label(p core.Profile) string {
	s := p.Tailnet
	if s == "" {
		s = p.Account
	}
	if s == "" {
		s = p.ID
	}
	if p.Account != "" && !strings.Contains(s, p.Account) {
		s += " (" + p.Account + ")"
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	rs := []rune(s)
	if len(rs) > 160 {
		s = string(rs[:160])
	}
	return "Tailscale - " + s
}
func cmd(args ...string) ([]byte, error) {
	ctx, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	return exec.CommandContext(ctx, nmcli, args...).Output()
}
func run() error {
	list := flag.Bool("list", false, "list saved Tailscale profiles (read only)")
	j := flag.Bool("json", false, "output profile list as JSON (read only)")
	version := flag.Bool("version", false, "print version")
	flag.Parse()
	if *version {
		fmt.Println("nm-tailscale-import 0.3.0")
		return nil
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	ctx, done := context.WithTimeout(context.Background(), 8*time.Second)
	defer done()
	ps, e := tsclient.New().Profiles(ctx)
	if e != nil {
		return errors.New("cannot list saved profiles; check tailscaled and your operator permissions")
	}
	if *j {
		return json.NewEncoder(os.Stdout).Encode(ps)
	}
	if *list {
		for _, p := range ps {
			fmt.Printf("%s\t%s\n", p.ID, label(p))
		}
		return nil
	}
	if os.Geteuid() == 0 {
		return errors.New("run as your desktop user, without sudo; NM authorizes via polkit")
	}
	u, e := user.Current()
	if e != nil {
		return e
	}
	if strings.ContainsAny(u.Username, ":,\n") {
		return errors.New("invalid username")
	}
	if len(ps) == 0 {
		fmt.Println("No saved profiles. Run tailscale login first.")
		return nil
	}
	output, e := cmd("-t", "-f", "UUID", "connection", "show")
	if e != nil {
		return errors.New("could not list NetworkManager connections")
	}
	existing := map[string]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		existing[strings.TrimSpace(line)] = true
	}
	for _, p := range ps {
		uid := uuid(u.Username, p.ID)
		if existing[uid] {
			fmt.Println("Already imported:", label(p))
			continue
		}
		_, e = cmd("connection", "add", "type", "vpn", "ifname", "*", "con-name", label(p), "connection.uuid", uid, "connection.permissions", "user:"+u.Username, "connection.autoconnect", "no", "vpn.service-type", core.Service, "vpn.data", core.ProfileKey+"="+p.ID, "vpn.timeout", "90", "ipv4.never-default", "yes", "ipv6.never-default", "yes")
		if e != nil {
			return fmt.Errorf("could not add profile %q; check NetworkManager permissions", p.ID)
		}
		existing[uid] = true
		fmt.Println("Added:", label(p))
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
