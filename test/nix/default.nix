{
  lib,
  buildGoModule,
  callPackage,
  testharness,
  root,
}:
let
  fs = lib.fileset;

  # Go sources, VM fixtures, module files, and the committed vendor tree — included
  # wholesale, because vendored packages may embed non-Go assets: edits to
  # the nix files or the docs never rebuild the suite. The examples are
  # consumer code, not suite inputs.
  e2eSrc = fs.toSource {
    inherit root;
    fileset = fs.difference
      (fs.union
        (fs.fileFilter (
          file:
          file.hasExt "go"
          || file.name == "go.mod"
          || file.name == "go.sum"
          || file.name == "modules.txt"
        ) root)
        (fs.unions [ (root + "/vendor") (root + "/test/data/e2e") ]))
      (root + "/examples");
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
