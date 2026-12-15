{
  description = "moonshell: queue, chain and watch shell commands with real progress, speed and ETA";

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = "0.1.0-dev";
    in
    {
      packages = forAll (pkgs: rec {
        moonshell = pkgs.buildGoModule {
          pname = "moonshell";
          inherit version;
          src = self;
          vendorHash = "sha256-yJbuLBqgplvClTzqq0GYGmGWnuYyozfs42SNDkt4ORg=";
          subPackages = [ "cmd/moonshell" ];
          env.CGO_ENABLED = "0";
          ldflags = [ "-s" "-w" "-X main.version=${version}" ];
          # subPackages limits the default tests to cmd/moonshell (none): run them all.
          checkPhase = ''
            runHook preCheck
            HOME=$TMPDIR go test ./...
            runHook postCheck
          '';
          meta = {
            description = "Queue, chain and watch shell commands with real progress, speed and ETA";
            homepage = "https://github.com/ZeroCode0c/moonshell";
            license = pkgs.lib.licenses.mit;
            mainProgram = "moonshell";
            platforms = pkgs.lib.platforms.linux;
          };
        };
        default = moonshell;
      });
    };
}
