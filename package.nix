{
  lib,
  callPackage,
  symlinkJoin,
  withPlasma ? true,
}: let
  backend = callPackage ./backend.nix {};
  plasma = callPackage ./plasma.nix {inherit backend;};
in
  if !withPlasma
  then backend
  else
    symlinkJoin {
      name = "networkmanager-tailscale";
      paths = [backend plasma];
      passthru = {
        inherit backend plasma;
        inherit (backend) networkManagerPlugin;
      };
      meta =
        backend.meta
        // {
          description = "Experimental NetworkManager VPN bridge for Tailscale with native Plasma editor";
        };
    }
