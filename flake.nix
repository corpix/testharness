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

        # The system under test: the CLI and the module set. The e2e suite and
        # the examples are consumers, not build inputs, so editing them never
        # rebuilds the CLI.
        goSources = fs.difference
          (fs.fileFilter (
            file: file.hasExt "go" || file.name == "go.mod" || file.name == "go.sum"
          ) ./.)
          (fs.unions [ ./test ./examples ]);

        testharness = buildGoModule {
          pname = "testharness";
          version = "0.0.0-dev";
          src = fs.toSource {
            root = ./.;
            fileset = goSources;
          };
          # updated whenever go.mod or go.sum changes; a mismatching build
          # reports the expected hash
          vendorHash = "sha256-EbY2rNomf2VveGWxo+GFq0rAfXo0rojlz8z2GNmmYVQ=";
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
            {
              # one check per VM topology; test/nix/default.nix exports them
              e2e = pkgs.callPackage ./test/nix {
                inherit testharness;
                root = ./.;
              };
            }.e2e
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
