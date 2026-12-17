# Only adds a package. No override of kdePackages or tailscale.
final: prev: {
  networkmanager-tailscale = final.callPackage ./package.nix {};
}
