# NetworkManager Tailscale

> **This project was generated entirely by ChatGPT (OpenAI GPT-6.2), based on the maintainer's requirements, testing, and feedback.** It is an experimental, AI-generated project. It is not affiliated with Tailscale, KDE, or the NetworkManager project.

Manage saved Tailscale and Headscale connections directly from KDE Plasma's native network settings and system tray, just like other NetworkManager VPNs.

Built for **NixOS and KDE Plasma 6**, without patching or rebuilding Plasma NetworkManager or the Tailscale daemon.

## Features

- Native VPN configuration editor for KDE Plasma 6, with a saved-account selector and automatic connection names.
- Connect, disconnect, and switch between saved Tailscale login profiles through NetworkManager.
- Support for existing profiles using Tailscale's official control plane or a compatible self-hosted control server such as Headscale.
- Event-driven synchronization with Tailscale at system startup and after external CLI changes (`tailscale up`, `down`, and `switch`), without periodic status polling during normal operation.
- CLI importer for creating NetworkManager connections from saved profiles.
- Installation through `networking.networkmanager.plugins`, using the system's own nixpkgs revision.
- Go backend using the official Tailscale LocalAPI client; standalone C++/Qt 6/KDE Frameworks 6 editor.

This project is a bridge to the existing `tailscaled` service, not a VPN implementation or a replacement for the official Tailscale client. Authentication, encryption, routing, DNS, exit nodes, and tunnel interfaces remain managed by Tailscale.

## Installation on NixOS

### Using a standalone package (no additional flake input)

Create a file named `networkmanager-tailscale.nix`:

```nix
{ callPackage, withPlasma ? true }:

let
  src = builtins.fetchGit {
    url = "https://github.com/jaanonim/networkmanager-tailscale.git";
    ref = "main";
    # Example pinned revision. Update when upgrading the plugin.
    rev = "993cab4a9935423166135c6092869c5698e97c19";
  };
in
callPackage "${src}/package.nix" {
  inherit withPlasma;
}
```

Add the package to your existing NixOS configuration:

```nix
{ pkgs, ... }:

{
  services.tailscale.enable = true;

  networking.networkmanager = {
    enable = true;
    plugins = [
      (pkgs.callPackage ./networkmanager-tailscale.nix {})
    ];
    unmanaged = [ "interface-name:tailscale0" ];
  };
}
```

This uses your system's nixpkgs and the matching Plasma and Tailscale versions. No overlay or additional flake input is required. Set `withPlasma = false` when calling the package to install only the backend.

### From a local checkout

```sh
git clone https://github.com/jaanonim/networkmanager-tailscale.git
```

Use the same NixOS configuration above, replacing the package expression with:

```nix
(pkgs.callPackage ./networkmanager-tailscale/package.nix {})
```

Keep the checkout beside your configuration, or adjust the relative path. For a Git-backed NixOS flake, make sure the required source files are tracked.

An optional [overlay](overlay.nix) and [flake](flake.nix) are also provided. When using the flake as an input, make its `nixpkgs` input follow your system's nixpkgs to avoid mixing incompatible Plasma versions.

### Apply the configuration

Build first, then activate locally:

```sh
sudo nixos-rebuild build
sudo nixos-rebuild switch
```

Use your usual `--flake` argument if applicable. Log out of Plasma and back in if the new editor does not appear immediately.

The package installs the VPN registration, D-Bus policy, udev rule, and a systemd synchronization service. On an already-running system, start the synchronizer if it has not started automatically:

```sh
sudo systemctl start nm-tailscale-sync.service
```

## Usage

First, sign in through the standard Tailscale client:

```sh
tailscale login
```

For a self-hosted control server:

```sh
tailscale login --login-server=https://headscale.example.com
```

Use the appropriate operator permissions for your system. If LocalAPI access is denied and you trust your desktop user to administer Tailscale, an administrator can grant operator access:

```sh
sudo tailscale set --operator="$USER"
```

This grants broad local Tailscale control, not just read access.

### KDE Plasma

1. Open **System Settings → Network → Connections**.
2. Add a new VPN connection and select **Tailscale**.
3. Choose an existing saved account. The connection name is suggested automatically.
4. Save the connection and activate it from the standard network applet.

Disconnect the active Tailscale VPN before activating another profile. A single Tailscale daemon supports only one active profile at a time.

### Command-line importer

Run as your desktop user, without sudo:

```sh
nm-tailscale-import --list   # List saved accounts
nm-tailscale-import --json   # Machine-readable profile list
nm-tailscale-import          # Create NetworkManager VPN connections
```

The importer creates per-user VPN connections with autoconnect disabled and does not overwrite previously imported connections.

### External state synchronization

If Tailscale is already running at boot, or is started from the CLI, the synchronization service requests activation of the corresponding existing NetworkManager VPN profile. It does not start a stopped Tailscale profile or create new NetworkManager connections.

An active VPN also follows external disconnects and profile changes. A matching saved NetworkManager connection and an active base network connection are required.

## Architecture

```mermaid
flowchart LR
    KDE["KDE Plasma VPN editor"] --> NM["NetworkManager"]
    NM --> VPN["nm-tailscale-service"]
    VPN --> TS["tailscaled LocalAPI"]
    TS -->|"IPN Bus events"| SYNC["nm-tailscale-sync"]
    NM -->|"D-Bus signals"| SYNC
    SYNC -->|"Adopt running profile"| NM
```

| Component | Purpose |
| --- | --- |
| `nm-tailscale-service` | NetworkManager VPN D-Bus service; selects and monitors the requested Tailscale profile. |
| `nm-tailscale-sync` | Systemd service; reconciles externally initiated state changes with saved NetworkManager connections. |
| `nm-tailscale-import` | Reads saved accounts and optionally creates NetworkManager VPN profiles. |
| Plasma editor | Dynamically loaded C++/Qt plugin for selecting saved accounts and editing VPN settings. |

The synchronization service subscribes to Tailscale's IPN Bus and relevant NetworkManager D-Bus signals. It performs an initial reconciliation and then reacts to events, coalescing bursts over a short window. Timers are used for bounded error retries, reconnection, and timeouts, rather than routine status polling.

The backend is built against the same Tailscale source and vendored Go dependencies provided by nixpkgs. The editor uses the matching `plasma-nm` source headers and links against its existing editor library. Neither upstream package is patched by this project.

## Development

The standalone flake provides packages for the backend and Plasma editor:

```sh
nix build .#backend -L
nix build .#plasma -L
nix build .#networkmanager-tailscale -L
nix flake check
```

The dependency-free Go lifecycle and synchronization logic can also be tested without Nix:

```sh
cd go
GOPROXY=off GOSUMDB=off go test -race ./core
go vet ./core
```

The Nix builds include additional tests for the Go adapters and an offscreen Qt test of the VPN editor. The project remains experimental: the core has unit and regression tests, and the editor and importer have been exercised on NixOS with Plasma 6, but full end-to-end coverage across versions and control servers is limited.

## Limitations and security

- Intended for trusted, single-user NixOS workstations. The VPN service and synchronizer run with root privileges; a user authorized to activate a VPN may be able to select any saved Tailscale profile.
- New accounts, expired logins, and device approval must currently be handled through the standard Tailscale client. Browser-based account addition from the KDE editor is not implemented in the current version.
- One active Tailscale profile at a time. Disconnecting an adopted VPN through NetworkManager stops that Tailscale connection.
- Control servers must have an address usable by NetworkManager's VPN gateway handling. A localhost-only server or one reachable only through the tunnel is not supported.
- No atomic transaction exists between the bridge and external Tailscale clients. Avoid simultaneous conflicting profile changes.
- The editor relies on private Plasma APIs, so it must match the installed `plasma-nm` version.
- The plugin does not store passwords or authentication keys. Tailscale retains responsibility for authentication and security of the tunnel.

Review the code before installing. Test from a local console rather than through an active Tailscale or SSH session, particularly when changing network configuration.

## Troubleshooting

```sh
nm-tailscale-import --list
nmcli connection show --active
systemctl status nm-tailscale-sync.service
journalctl -b -u nm-tailscale-sync.service --no-pager
journalctl -b -u NetworkManager --no-pager
journalctl -b -u tailscaled --no-pager
```

If the Tailscale editor does not appear, verify that the plugin was installed with `withPlasma = true`, log back into Plasma, and check that the package was built using the same nixpkgs revision as the desktop.

When reporting a problem, include your NixOS/nixpkgs revision, Plasma version, Tailscale version, steps to reproduce, and relevant logs. Remove account names, authentication URLs, tokens, and private network details before posting.

## License

[GPL-2.0-or-later](LICENSE). Upstream dependencies retain their respective licenses.
