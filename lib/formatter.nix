# The repository's formatter: `nix fmt` (and so CI's format check), the
# format-on-save service (home/services/auto-format.nix) and autoship all run
# it. treefmt dispatches by file type; given paths, it formats only those.
#
#   Nix            nixpkgs-fmt
#   Go             gofmt
#   Shell          shfmt -i 2 -ci
#   TypeScript, JavaScript, CSS, HTML, JSON, YAML, Markdown   prettier (.prettierrc.json)
#
# Never formatted: secrets/ (sops files: reformatting breaks their MAC),
# patches, lock files, generated and vendored files, QML (qmlformat reorders
# members; the Caelestia pages are formatted by hand).
{ pkgs }:
let
  config = (pkgs.formats.toml { }).generate "treefmt.toml" {
    global.excludes = [
      "secrets/**"
      ".sops.yaml"
      "*.patch"
      "*.lock"
      "flake.lock"
      "**/package-lock.json"
      "**/tsconfig.tsbuildinfo"
      "vendor/**"
      "**/node_modules/**"
      "*.qml"
    ];
    formatter = {
      nix = {
        command = "${pkgs.nixpkgs-fmt}/bin/nixpkgs-fmt";
        includes = [ "*.nix" ];
      };
      go = {
        command = "${pkgs.go}/bin/gofmt";
        options = [ "-w" ];
        includes = [ "*.go" ];
      };
      shell = {
        command = "${pkgs.shfmt}/bin/shfmt";
        options = [ "-w" "-i" "2" "-ci" ];
        includes = [ "*.sh" ];
      };
      prettier = {
        command = "${pkgs.prettier}/bin/prettier";
        options = [ "--write" "--log-level" "warn" ];
        includes = [ "*.ts" "*.tsx" "*.js" "*.mjs" "*.css" "*.html" "*.json" "*.yaml" "*.yml" "*.md" ];
      };
    };
  };
in
pkgs.writeShellApplication {
  name = "ivali-fmt";
  runtimeInputs = [ pkgs.treefmt pkgs.git ];
  text = ''
    # Run from anywhere inside the checkout; no paths: the whole tree.
    root="$(git rev-parse --show-toplevel)"
    exec treefmt --config-file ${config} --tree-root "$root" --on-unmatched debug --no-cache "$@"
  '';
}
