{
  description = "testscript API consumer development shell";

  inputs.omnixiah.url = "tarball+https://git.tatikoma.dev/omnixiah/omnixiah/archive/master.tar.gz";

  outputs =
    { self, omnixiah }:
    let
      inherit (omnixiah.inputs.flake-utils.lib) eachDefaultSystem;
    in
    eachDefaultSystem (
      system:
      let
        pkgs = omnixiah.pkgs.${system};
        inherit (pkgs)
          buildGoModule
          go
          just
          lib
          mkShell
          ;
        fs = lib.fileset;

        # The system under test: the CLI, the module set, and the committed
        # vendor tree. The vendor directory is included wholesale: vendored
        # packages may embed non-Go assets. Host tests, VM tests, fixtures,
        # and examples are outside the packaged CLI's source set.
        goSources = fs.difference
          (fs.union
            (fs.fileFilter (
              file:
              (file.hasExt "go" && !(lib.hasSuffix "_test.go" file.name))
              || file.name == "go.mod"
              || file.name == "go.sum"
              || file.name == "modules.txt"
            ) ./.)
            (./. + "/vendor"))
          (fs.unions [ ./test ./examples ./internal/test ]);

        testharness = buildGoModule {
          pname = "testharness";
          version = "0.0.0-dev";
          src = fs.toSource {
            root = ./.;
            fileset = goSources;
          };
          # dependencies are vendored and committed: no module fetch
          vendorHash = null;
          subPackages = [ "cmd/testharness" ];
          doCheck = false;
          meta.mainProgram = "testharness";
        };
      in
      {
        packages = {
          testharness = testharness;
          default = testharness;
        };

        checks =
          if pkgs.stdenv.hostPlatform.isLinux then
            lib.filterAttrs
              (name: _: builtins.match "e2e(-.*)?" name != null)
              (pkgs.callPackage ./test/nix {
                inherit goSources testharness;
                root = ./.;
              })
          else
            { };

        devShells.default = mkShell {
          packages = [
            go
            just
          ];

          shellHook = ''
            export GOTELEMETRY=off
            export GOPRIVATE=git.tatikoma.dev/
            export GOTOOLCHAIN=path
            export GOSUMDB=off
            export GOPROXY=https://goproxy.tatikoma.dev
            export GOPATH=$(go env GOPATH)
          '';
        };
      }
    );
}
