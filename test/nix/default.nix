{
  lib,
  buildGoModule,
  callPackage,
  testharness,
  root,
}:
let
  fs = lib.fileset;

  # Go sources and module files only: edits to the nix files or the docs never
  # rebuild the suite. The examples are consumer code, not suite inputs.
  e2eSrc = fs.toSource {
    inherit root;
    fileset = fs.difference
      (fs.fileFilter (
        file: file.hasExt "go" || file.name == "go.mod" || file.name == "go.sum"
      ) root)
      (root + "/examples");
  };

  # The e2e suite: one binary, its feature-grouped test files compiled in.
  # It shares the CLI derivation's module fetch, so the vendor hash is defined
  # once; a dependency used only under the e2e tag needs proxyVendor = true on
  # the CLI derivation.
  e2eSuite = (
    buildGoModule {
      pname = "testharness-e2e";
      version = testharness.version;
      src = e2eSrc;
      vendorHash = testharness.vendorHash;
      buildTestBinaries = true;
      tags = [ "e2e" ];
      subPackages = [ "test/e2e" ];
      postInstall = ''
        mv "$out/bin/e2e.test" "$out/bin/testharness-e2e"
      '';
      meta.mainProgram = "testharness-e2e";
    }
  ).overrideAttrs {
    goModules = testharness.goModules;
  };
in
{
  # One check per VM topology: e2e for the single-machine suite, e2e-<name>
  # for future topologies. `just test-e2e` discovers them by prefix.
  e2e = callPackage ./vm.nix {
    inherit testharness e2eSuite;
  };
}
