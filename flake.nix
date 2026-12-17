{
  description = "Experimental standalone NetworkManager Tailscale plugin (Go + Plasma 6)";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  outputs = { self, nixpkgs }:
    let
      forSystems = f: nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" ] (system:
        f (import nixpkgs { inherit system; overlays = [ self.overlays.default ]; }));
    in {
      overlays.default = import ./overlay.nix;
      packages = forSystems (pkgs: {
        default = pkgs.networkmanager-tailscale;
        networkmanager-tailscale = pkgs.networkmanager-tailscale;
        backend = pkgs.networkmanager-tailscale.override { withPlasma = false; };
        plasma = pkgs.networkmanager-tailscale.plasma;
      });
      checks = forSystems (pkgs: {
        backend = pkgs.networkmanager-tailscale.backend;
        plasma = pkgs.networkmanager-tailscale.plasma;
      });
    };
}
