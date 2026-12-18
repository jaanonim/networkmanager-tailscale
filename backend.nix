{ lib, stdenvNoCC, tailscale, networkmanager }:
# Reuse nixpkgs' exact Tailscale source, toolchain and fixed-output vendor tree.
# Build only our three binaries. No patched/rebuilt tailscaled, no fake vendorHash.
assert lib.assertMsg (tailscale ? goModules && tailscale ? src && !(tailscale.proxyVendor or false))
  "nm-tailscale requires a nixpkgs Tailscale derivation exposing its vendored Go modules";
stdenvNoCC.mkDerivation {
  pname = "networkmanager-tailscale-backend";
  version = "0.3.0";
  inherit (tailscale) src;
  # Includes the Go compiler selected by the Tailscale derivation (not necessarily
  # the nixpkgs default Go version), as well as harmless packaging hooks.
  inherit (tailscale) nativeBuildInputs;
  patches = tailscale.patches or [];
  strictDeps = true;
  dontConfigure = true;
  env = {
    CGO_ENABLED = "0";
    GOPROXY = "off";
    GOSUMDB = "off";
    GOTOOLCHAIN = "local";
    GOWORK = "off";
    GOFLAGS = "-mod=vendor -trimpath";
  };
  postPatch = (tailscale.postPatch or "") + ''
    mkdir -p cmd/nm-tailscale
    cp -R ${./go}/. cmd/nm-tailscale/
    chmod -R u+w cmd/nm-tailscale
    rm cmd/nm-tailscale/go.mod
    rm -rf vendor
    ln -s ${tailscale.goModules} vendor
  '';
  buildPhase = ''
    runHook preBuild
    export GOCACHE="$TMPDIR/go-cache" GOPATH="$TMPDIR/go"
    mkdir -p bin
    go build -ldflags '-s -w -buildid=' -o bin/nm-tailscale-service ./cmd/nm-tailscale/cmd/nm-tailscale-service
    go build -ldflags '-s -w -buildid= -X main.nmcli=${lib.getExe' networkmanager "nmcli"}' -o bin/nm-tailscale-import ./cmd/nm-tailscale/cmd/nm-tailscale-import
    go build -ldflags '-s -w -buildid=' -o bin/nm-tailscale-sync ./cmd/nm-tailscale/cmd/nm-tailscale-sync
    runHook postBuild
  '';
  doCheck = true;
  checkPhase = ''
    runHook preCheck
    export GOCACHE="$TMPDIR/go-cache" GOPATH="$TMPDIR/go"
    go test ./cmd/nm-tailscale/...
    runHook postCheck
  '';
  installPhase = ''
    runHook preInstall
    install -Dm755 bin/nm-tailscale-service "$out/libexec/nm-tailscale-service"
    install -Dm755 bin/nm-tailscale-import "$out/bin/nm-tailscale-import"
    install -Dm755 bin/nm-tailscale-sync "$out/libexec/nm-tailscale-sync"
    install -Dm644 ${./data/nm-tailscale-sync.service} "$out/lib/systemd/system/nm-tailscale-sync.service"
    substituteInPlace "$out/lib/systemd/system/nm-tailscale-sync.service" \
      --replace-fail @sync@ "$out/libexec/nm-tailscale-sync"
    install -Dm644 ${./data/nm-tailscale-sync.conf} "$out/lib/systemd/system/NetworkManager.service.d/90-nm-tailscale-sync.conf"
    install -Dm644 ${./data/nm-tailscale-service.name} "$out/lib/NetworkManager/VPN/nm-tailscale-service.name"
    substituteInPlace "$out/lib/NetworkManager/VPN/nm-tailscale-service.name" \
      --replace-fail @service@ "$out/libexec/nm-tailscale-service"
    install -Dm644 ${./data/nm-tailscale-service.conf} "$out/share/dbus-1/system.d/nm-tailscale-service.conf"
    install -Dm644 ${./data/90-nm-tailscale-unmanaged.rules} "$out/lib/udev/rules.d/90-nm-tailscale-unmanaged.rules"
    runHook postInstall
  '';
  doInstallCheck = stdenvNoCC.buildPlatform.canExecute stdenvNoCC.hostPlatform;
  installCheckPhase = ''
    runHook preInstallCheck
    "$out/bin/nm-tailscale-import" --version | grep -Fx 'nm-tailscale-import 0.3.0'
    "$out/libexec/nm-tailscale-service" --version | grep -Fx 'nm-tailscale-service 0.3.0'
    runHook postInstallCheck
  '';
  passthru.networkManagerPlugin = "VPN/nm-tailscale-service.name";
  meta = {
    description = "Experimental NetworkManager VPN bridge for saved Tailscale profiles";
    platforms = lib.platforms.linux;
    mainProgram = "nm-tailscale-import";
    license = lib.licenses.gpl2Plus;
  };
}
