# NetworkManager Tailscale 0.3.0 (experimental source release)

NixOS / Plasma 6 VPN bridge for saved Tailscale login profiles. It is not a
Tailscale daemon replacement and is not an official Tailscale or KDE project.
This release removes Python and does not override `plasma-nm`.

## Status and safety

The external-state synchronization fix adds a persistent root service, an
adopt-only activation mode and a shared runtime lock. The independent Go
core is covered by regression tests for boot, external up/down/switch and
failed adoption; the full Nix build and real NM/Tailscale integration still
need local validation. The feature for browser-based account addition is
not included in this branch.

**Only the independent Go lifecycle core was compiled and tested in the authoring
environment (13 mocked tests passed; see `core-test-results.txt`).** Nix was not
installed, network access to Go module proxy was unavailable, and no Qt/KDE or
live NetworkManager/Tailscale session was available. The complete Go binaries,
Nix derivations, C++ plugin and live VPN activation have not been verified.
`nix build` runs additional tests including the C++ module loader; those tests
are provided but not yet executed. Treat this as a source prototype and review it
before installation. Do not test over SSH, an active Tailscale remote session,
or on a machine that needs continuous tailnet access.

The bridge is intended for a trusted single-user workstation. NetworkManager
runs the backend as root and its normal polkit policy controls who can activate
or create VPN profiles. Any user who can create and activate this VPN type may
be able to select any saved Tailscale login; do not install on a shared or
untrusted multi-user system. The GUI/helper runs unprivileged and observes
Tailscale's LocalAPI permissions. Do not run Plasma as root. The bridge never
stores credentials or auth keys.

## What changed from 0.2

* Go service with godbus and the official `tailscale.com/client/local` client.
  No Tailscale subprocess for activation, status, profile switching or shutdown.
* `WatchIPNBus` state/preference events; no steady-state status polling. Only the `WantRunning` bit
  is edited; saved DNS, exit node, routes and authentication settings stay with
  Tailscale. NetworkManager receives minimal VPN metadata including an external
  control-plane gateway. NM may add a host route to that gateway; actual tunnel
  IP configuration remains under tailscaled.
* One dynamically loaded C++/Qt6/KF6 plugin. It uses private headers from the
  exact nixpkgs Plasma source and links the existing libplasmanm_editor.so; no
  modifications to KDE or full Plasma build. Nix may still build missing
  upstream dependencies if binary substitutes are unavailable.
* Same VPN service name and `profile-id` key as v0.2, so saved NM profiles can
  be retained. CLI importer retains the old deterministic UUID algorithm.
* No fake vendorHash. The backend builds only our three binaries within the
  Tailscale source module at build time, using `pkgs.tailscale.src`, its matching
  Go toolchain and `pkgs.tailscale.goModules` (fixed-output vendor tree). It does
  not modify the installed daemon. This is intentionally nixpkgs-specific, and
  depends on those derivation attributes and the APIs available in that revision.
  The standalone `go/go.mod` is only for the dependency-free core tests.

## NixOS installation (using your own locked nixpkgs)

Unpack this directory beside your system configuration. For a Git-backed flake,
add the directory to Git before evaluating the system. Remove the old 0.2
`plasma-overlay.nix` or any old overlay that overrides `kdePackages.plasma-nm`.
Use the normal NixOS Plasma 6 desktop with `qt.enable = true` (the Plasma module
sets this automatically).

```nix
{ pkgs, ... }:
{
  networking.networkmanager = {
    enable = true;
    plugins = [
      (pkgs.callPackage ./networkmanager-tailscale-0.3.0/package.nix {
        withPlasma = true;
      })
      # pkgs.networkmanager-openvpn
    ];
    unmanaged = [ "interface-name:tailscale0" ];
  };
  services.tailscale.enable = true;
}
```

Merge this snippet into your existing options. Do not replace your existing VPN
plugin list or unmanaged interface list. `withPlasma` defaults to true; set
false to build only Go. An optional overlay adds the package name without
modifying existing packages:

```nix
nixpkgs.overlays = [ (import ./networkmanager-tailscale-0.3.0/overlay.nix) ];
networking.networkmanager.plugins = [ pkgs.networkmanager-tailscale ];
```

For flake users, `overlays.default` is equivalent to that optional overlay.
Use `inputs.<name>.inputs.nixpkgs.follows = "nixpkgs"` if using the local project
as a flake input. There is deliberately no supplied flake.lock; if building the
project on its own, `nix flake lock` will pin the revision. For production and
ABI matching, prefer building with the same pkgs instance as the system.

### Build and inspect before activation

In the extracted directory, the following commands resolve the project's own
nixpkgs input (which might differ from your system's pinned nixpkgs):

```sh
nix build .#backend -L
nix build .#plasma -L
nix build .#networkmanager-tailscale -L
```

To test the system's actual nixpkgs revision, add the package to configuration,
then use `sudo nixos-rebuild build` (with your usual `--flake ...` argument if
needed). This builds without switching. If successful, locally run
`sudo nixos-rebuild switch` with the same configuration. Log out of Plasma and
back in so KDE sees the Qt plugin in its profile. Do not use manual /usr installs.

`networkManagerPlugin = "VPN/nm-tailscale-service.name"` registers the service;
NixOS links the metadata, installs the package, D-Bus policy and udev rule. The
optional GUI is installed into the matching `${qtbase.qtPluginPrefix}/plasma/network/vpn`
path in the package, which is exposed via NixOS's Qt profile configuration.
If the desktop cannot find it, see troubleshooting before changing Qt paths.

## Usage

1. Sign in at least once with `tailscale login` (or use your existing logins).
   This version does not implement first-time OAuth or reauthentication inside
   KDE. If the desktop user cannot read LocalAPI, and you want them to manage
   Tailscale, explicitly grant operator access once with
   `sudo tailscale set --operator="$USER"`. This grants broad local Tailscale
   control to that user, not just profile listing; do not grant it casually.
2. In KDE System Settings > Network > Connections, select Add > VPN > Tailscale,
   choose a saved profile, give the connection a name, and save it. Restrict
   the connection to your user in the permissions setting where appropriate.
3. Activate the saved VPN in the standard KDE networks widget. Disconnect it
   before activating a different Tailscale VPN. A single daemon only has one
   active profile, and the service rejects a concurrent NM activation.

Alternative import (run as the desktop user, not sudo):

```sh
nm-tailscale-import --list
nm-tailscale-import --json
nm-tailscale-import
nmcli connection show
```

The importer creates per-user NM VPN profiles with no autoconnect and with
never-default flags. It uses `nmcli` only for NM profile creation. Existing UUIDs
are skipped, not overwritten. If saving from KDE, prefer no VPN autoconnect,
no additional NM IP/routes/DNS configuration; Tailscale manages these itself.

## Lifecycle / limitations

Activation selects the requested saved profile (this can disconnect a previously
selected external Tailscale session), then changes only WantRunning. It reports
success once the requested profile is Running and a valid control-plane address
is resolved. Failed activation cleans up the selected profile, but does not
restore the previous profile; reselect it manually if needed. If someone changes
or stops the profile outside NM, the service detects it and marks the NM VPN as
stopped without deliberately stopping a different profile. There is no atomic
compare-and-set in LocalAPI; avoid concurrent external Tailscale commands during
activation and cleanup. An already-running matching profile can be adopted by
NM; disconnecting from NM will stop it. A daemon externally started while NM
is disconnected is picked up by the packaged `nm-tailscale-sync.service`.
The synchronizer subscribes to Tailscale's IPN Bus (initial state and
preferences, subsequent state/preference changes) and relevant NetworkManager
D-Bus signals (active/base connections, saved profile changes and service
ownership). It reconciles once at startup and on events, merging bursts over
150 ms. Peer/traffic events are ignored. There is no periodic status poll in
the synchronizer or active VPN monitor. Temporary errors use bounded backoff
retries (five attempts after the first failure); an unavailable IPN stream is
resubscribed with a 1–30 second backoff and fresh initial state. If NM accepts
an adoption but fails to activate it, a 30-second event-only cooldown avoids
self-triggered activation loops; it does not schedule another reconciliation.
After the base connection becomes available, NM's change signal wakes the
synchronizer. It asks NM to adopt an
existing saved VPN connection with the matching profile ID, never a different
profile or an unsaved account. Adoption does not start or switch tailscaled,
and failed adoption leaves an externally running tunnel alone. Once adopted,
an explicit disconnect from NM stops that profile. External `tailscale down`
and `tailscale switch` are observed by the active VPN service, and the
synchronizer picks up a new running profile when the old NM VPN has gone away.
If duplicate saved connections refer to one profile, the most recently used
one wins, with UUID as a deterministic tie breaker.

The package installs a systemd unit and a NetworkManager.service drop-in
with a Wants dependency. NixOS includes plugin packages in systemd.packages,
so no extra module or flake input is needed. After an in-place upgrade with
NetworkManager already running, start the synchronizer once if it has not
been started by a NetworkManager restart:

```sh
sudo systemctl start nm-tailscale-sync.service
systemctl status nm-tailscale-sync.service
journalctl -b -u nm-tailscale-sync.service --no-pager
```

A root-owned runtime lock coordinates NM activation/cleanup and reconciliation.
A pending adopt-only marker prevents delayed automatic activation from
restarting a stopped profile. If an ambiguous transport failure leaves a
pending marker, a subsequent manual activation of that profile may need
one retry. The bridge still has no atomic transaction with external Tailscale
clients; avoid simultaneous conflicting manual operations. Saved per-user
connections may become eligible only after the user logs in; an NM-managed
base connection is required. There is no automatic creation of new VPN
connections, and no passwordless authorization rule is added. A service exit
preserves the daemon's state when possible; NM may still explicitly request
Disconnect during shutdown, which stops the profile as before.

Login expiry and approval requirements currently produce a VPN login failure.
Authenticate through the standard Tailscale client and try again. Headscale
can be selected if its profile is already saved and its control server has a
usable address, but Headscale compatibility has not been tested. An external
control server reachable only through the tunnel or a localhost-only control
server is not supported by the gateway handling in this version. Device state,
DNS, routing and packet handling belong to `tailscaled`.

The KDE editor depends on private Plasma APIs, so a new Plasma release can
require a small source update. The project does not build Plasma from source
itself. The matching installed `plasma-nm` remains a build/runtime dependency.

## Verification and troubleshooting

```sh
# Tests that were actually run here (Go 1.23.2, no network required):
cd go
GOPROXY=off GOSUMDB=off go test -v ./core
```

The Nix build also compiles all three programs and runs service configuration, D-Bus
introspection XML and importer UUID tests; the Plasma derivation runs a CTest
which loads its shared library and checks metadata. No actual daemon is needed
for those build-time checks. Live integration still needs a local test.

```sh
# Run from a local terminal, after switching and logging into Plasma again:
ls -l /etc/NetworkManager/VPN/nm-tailscale-service.name
find -L /run/current-system/sw/lib -name '*tailscaleui.so' -print
printf '%s\n' "$QT_PLUGIN_PATH"
nm-tailscale-import --list
nmcli connection show
journalctl -b -u NetworkManager --no-pager -n 100
journalctl -b -u tailscaled --no-pager -n 100
```

If the plugin appears in NM but not in KDE, inspect the system-profile Qt plugin
path and log back in. Check that the exact `plasma-nm` version installed by your
system is used in the plugin derivation. Try `withPlasma = false` to isolate the
backend build. Do not add a system-wide arbitrary LD_LIBRARY_PATH.

Live verification checklist: create a test profile, connect and verify peer
reachability; disconnect and verify NM state and `tailscale status`; activate
another saved profile; verify existing DNS/exit node settings are unchanged;
try an expired profile; test external `tailscale down` and external switching;
restart NM locally and check adoption; reboot with a running saved profile;
run external tailscale up/down and verify that the NM active connection follows. Test an actual Plasma editor save/reopen.
Use local access and avoid production connectivity. Logs may contain account
names or auth links; redact sensitive content before sharing.

To roll back, remove this package from the NM plugins list, rebuild, and log
out/in; remove the saved test NM profiles if desired. Your Tailscale credentials
remain managed by tailscaled. If the bridge was active, disconnect locally
before removal. `sudo nixos-rebuild switch --rollback` is a system rollback
option, not a way to restore previous Tailscale session state.

## Source references

* https://github.com/tailscale/tailscale/tree/main/client/local
* https://github.com/NixOS/nixpkgs/blob/nixos-unstable/pkgs/by-name/ta/tailscale/package.nix
* https://github.com/NixOS/nixpkgs/blob/nixos-unstable/nixos/modules/services/networking/networkmanager.nix
* https://github.com/NixOS/nixpkgs/blob/nixos-unstable/nixos/modules/config/qt.nix
* https://github.com/KDE/plasma-nm/blob/master/libs/editor/vpnuiplugin.cpp
* https://github.com/KDE/plasma-nm/blob/master/vpn/openvpn/CMakeLists.txt
* https://github.com/NetworkManager/NetworkManager/blob/main/introspection/org.freedesktop.NetworkManager.VPN.Plugin.xml

Project source: GPL-2.0-or-later; upstream dependencies retain their respective licenses.
