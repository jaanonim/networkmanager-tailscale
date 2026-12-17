{ pkgs, ... }:
{
  networking.networkmanager = {
    enable = true;
    plugins = [
      (pkgs.callPackage ./package.nix { withPlasma = true; })
      # pkgs.networkmanager-openvpn
    ];
    unmanaged = [ "interface-name:tailscale0" ];
  };
  services.tailscale.enable = true;
}
