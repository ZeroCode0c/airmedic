{
  description = "airmedic: Wi-Fi diagnostics CLI with a local, token-protected live dashboard";

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = nixpkgs.lib.removeSuffix "\n" (builtins.readFile ./VERSION);
    in
    {
      packages = forAll (pkgs: rec {
        # The dashboard has its own lockfile, so it is built on its own and embedded.
        airmedic-web = pkgs.buildNpmPackage {
          pname = "airmedic-web";
          inherit version;
          src = ./web;
          npmDepsHash = "sha256-Yz/8GpMCTovWoX0tV6F/hoivalAgN80mSyDTMqB0uN4=";
          installPhase = ''
            runHook preInstall
            cp -r dist $out
            runHook postInstall
          '';
        };

        airmedic = pkgs.buildGoModule {
          pname = "airmedic";
          inherit version;
          src = self;
          vendorHash = "sha256-JvQ1HgRUE/3QOtlGE61MArEvB/KzCzByiPTj6ittHfQ=";
          subPackages = [ "cmd/airmedic" ];
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" "-X main.version=${version}" ];

          preBuild = ''
            cp -r ${airmedic-web}/. webui/dist/
            chmod -R u+w webui/dist
          '';

          # Tests run on the whole module, not only subPackages; no network in the sandbox.
          checkPhase = ''
            runHook preCheck
            HOME=$TMPDIR go test ./...
            runHook postCheck
          '';

          # Everything is read through D-Bus, netlink, /proc and sockets; these tools
          # are only fallbacks, so they go last in PATH (nmcli comes from the system).
          nativeBuildInputs = [ pkgs.makeWrapper ];
          postInstall = ''
            wrapProgram $out/bin/airmedic \
              --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.iputils pkgs.iw ]}
          '';

          meta = {
            description = "Wi-Fi diagnostics CLI with a local, token-protected live dashboard";
            homepage = "https://github.com/ZeroCode0c/airmedic";
            license = pkgs.lib.licenses.mit;
            mainProgram = "airmedic";
            platforms = pkgs.lib.platforms.linux;
          };
        };
        default = airmedic;
      });
    };
}
