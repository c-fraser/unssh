{
  description = "unssh";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAll = f: nixpkgs.lib.genAttrs systems (s: f nixpkgs.legacyPackages.${s});
    in
    {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            just
            goreleaser
            git
          ];
        };
      });

      packages = forAll (pkgs: {
        default = pkgs.buildGoModule {
          pname = "unssh";
          version = "dev";
          src = self;
          # update after dependency changes, nix build reports the expected hash on mismatch
          vendorHash = "sha256-Beb+HFU62U8/eleBwpnLm0FfXPvhmGHowZVoIoy5syk=";
          env.CGO_ENABLED = 0;
          ldflags = [
            "-s"
            "-w"
          ];
        };
      });
    };
}
