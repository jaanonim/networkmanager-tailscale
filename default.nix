{ pkgs ? import <nixpkgs> {}, withPlasma ? true }:
pkgs.callPackage ./package.nix { inherit withPlasma; }
