# The phone web app (issue #150): Vite builds dist/, which the API serves at
# / on the tailnet socket (IVALI_API_WEB_DIR). The build typechecks and runs
# the vitest suite; a failing test fails the build.
{ lib, buildNpmPackage, nodejs_22 }:

buildNpmPackage {
  pname = "ivali-web";
  version = "1.0.0";

  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.difference ./. (lib.fileset.unions [
      (lib.fileset.maybeMissing ./node_modules)
      (lib.fileset.maybeMissing ./dist)
      ./package.nix
    ]);
  };

  nodejs = nodejs_22;
  npmDepsHash = "sha256-N5cvdevE9DZp1nD2oSm5AhS4UiCdbGAyG34aKTBVi5w=";

  doCheck = true;
  checkPhase = ''
    runHook preCheck
    npm test
    runHook postCheck
  '';

  installPhase = ''
    runHook preInstall
    cp -r dist $out
    runHook postInstall
  '';
}
