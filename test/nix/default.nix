{
  lib,
  buildGoModule,
  callPackage,
  goSources,
  testharness,
  root,
}:
let
  fs = lib.fileset;

  # Include all Go sources for the VM build and retain the CLI's module and
  # vendor files alongside the embedded VM fixtures.
  e2eSrc = fs.toSource {
    inherit root;
    fileset = fs.unions [
      goSources
      (fs.fileFilter (file: file.hasExt "go") root)
      (root + "/test/data/e2e")
      (fs.difference (root + "/test/data/grpc") (root + "/test/data/grpc/api"))
    ];
  };

  # The e2e suite: one binary, its feature-grouped test files compiled in.
  # It builds from the same committed vendor tree as the CLI, so the module
  # set is defined once. The Go test binary embeds the VM fixtures.
  e2eSuite = buildGoModule {
    pname = "testharness-e2e";
    version = testharness.version;
    src = e2eSrc;
    vendorHash = null;
    buildTestBinaries = true;
    doCheck = false;
    tags = [ "e2e" ];
    subPackages = [ "test/e2e" ];
    postInstall = ''
      mv "$out/bin/e2e.test" "$out/bin/testharness-e2e"
    '';
    meta.mainProgram = "testharness-e2e";
  };
in
{
  # One check per VM topology: e2e for the single-machine suite, e2e-<name>
  # for future topologies. `just test-e2e` discovers them by prefix.
  e2e = callPackage ./vm.nix {
    inherit testharness e2eSuite;
  };
}
