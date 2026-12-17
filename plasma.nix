{ lib, stdenv, cmake, pkg-config, kdePackages, networkmanager, backend }:
let
  inherit (kdePackages) plasma-nm qtbase kcoreaddons kwidgetsaddons networkmanager-qt;
in
stdenv.mkDerivation {
  pname = "networkmanager-tailscale-plasma";
  version = "0.3.0";
  src = ./plasma;
  # This is a leaf module. Read the matching source headers, link the already
  # built editor library. Never override or rebuild the upstream plasma-nm.
  nativeBuildInputs = [ cmake pkg-config qtbase ];
  buildInputs = [ qtbase kcoreaddons kwidgetsaddons networkmanager-qt networkmanager plasma-nm ];
  strictDeps = true;
  dontWrapQtApps = true;
  postPatch = ''
    substituteInPlace tailscaleui.cpp \
      --replace-fail @profileHelper@ '${backend}/bin/nm-tailscale-import'
    mkdir -p plasma-nm-headers
    if [ -d ${plasma-nm.src} ]; then
      cp -R ${plasma-nm.src}/. plasma-nm-headers/
    else
      tar -xf ${plasma-nm.src} -C plasma-nm-headers --strip-components=1
    fi
  '';
  cmakeFlags = [
    "-DPLASMA_NM_LIBDIR=${lib.getLib plasma-nm}/lib"
    "-DQT_PLUGIN_DIR=${qtbase.qtPluginPrefix}"
    "-DBUILD_TESTING=ON"
  ];
  preConfigure = ''
    cmakeFlagsArray+=("-DPLASMA_NM_SOURCE=$PWD/plasma-nm-headers")
  '';
  doCheck = stdenv.buildPlatform.canExecute stdenv.hostPlatform;
  meta = {
    description = "Standalone Plasma 6 VPN configuration editor for Tailscale";
    platforms = lib.platforms.linux;
    license = lib.licenses.gpl2Plus;
  };
}
