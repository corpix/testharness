{
  description = "testscript API consumer development shell";

  inputs = {
    omnixiah.url = "tarball+https://git.tatikoma.dev/omnixiah/omnixiah/archive/master.tar.gz";
    overlay.url = "tarball+https://git.tatikoma.dev/infra/overlay/archive/master.tar.gz";
    overlay.inputs.omnixiah.follows = "omnixiah";
  };

  outputs =
    inputs@{
      self,
      omnixiah,
      overlay,
    }:
    let
      inherit (omnixiah.inputs)
        treefmt-nix
        ;
      inherit (omnixiah.inputs.flake-utils.lib)
        eachDefaultSystem
        ;
    in
    eachDefaultSystem (
      arch:
      let
        inherit (omnixiah.lib)
          fileset
          filterAttrs
          hasSuffix
          composeManyExtensions
          ;
        pkgs = omnixiah.pkgs.${arch}.extend (composeManyExtensions [
          overlay.overlays.default
          (
            final: prev:
            let
              inherit (prev)
                fetchurl
                ;
            in
            {
              gotools = prev.gotools.overrideAttrs (oldAttrs: {
                patches = (oldAttrs.patches or [ ]) ++ [
                  (fetchurl {
                    # https://github.com/golang/go/issues/64271
                    # required for ci to properly check imports fmt
                    url = "https://patch-diff.githubusercontent.com/raw/golang/tools/pull/554.patch";
                    hash = "sha256-I3pQSDi1JYRZ55SDtNXoA3u6Aqd3qrx+PBeLPe4EGQE=";
                  })
                ];
              });
            }
          )
        ]);

        inherit (pkgs)
          buildGoModule
          ;
        inherit (builtins)
          match
          concatStringsSep
          readFile
          fromJSON
          concatMap
          attrNames
          isList
          ;

        treefmtEval = treefmt-nix.lib.evalModule pkgs {
          projectRootFile = "flake.nix";

          programs.deadnix.enable = true;
          programs.deadnix.priority = 1;
          programs.deadnix.no-lambda-arg = true;

          programs.statix.enable = true;
          programs.statix.priority = 2;

          programs.nixfmt.enable = true;
          programs.nixfmt.priority = 3;

          programs.golines.enable = true;
          programs.gofumpt.enable = true;
          programs.goimports.enable = true;

          settings.formatter.golines.priority = 4;
          settings.formatter.gofumpt.priority = 5;
          settings.formatter.goimports.priority = 6;
          settings.formatter.golines.options = [
            "-m"
            "120"
          ];
          settings.formatter.goimports.options = [
            "-regroup"
            "-format-only"
            "-local"
            "git.tatikoma.dev/"
          ];

          settings.global.excludes = [
            "vendor/*"
          ];
        };

        fmt-check = pkgs.runCommand "fmt-check" { } ''
          cp -r ${self} src
          chmod -R u+w src
          cd src
          ${treefmtEval.config.build.wrapper}/bin/treefmt --ci
          touch $out
        '';

        flakeInputs =
          let
            lock = fromJSON (readFile ./flake.lock);
            walk =
              node: inputs:
              concatMap (
                name:
                let
                  edge = lock.nodes.${node}.inputs.${name};
                  input = inputs.${name};
                in
                if isList edge then
                  [ ]
                else
                  [ "${input.sourceInfo.outPath or input.outPath}" ] ++ walk edge (input.inputs or { })
              ) (attrNames (lock.nodes.${node}.inputs or { }));
          in
          walk lock.root inputs;

        # The system under test: the CLI, the module set, and the committed
        # vendor tree. The vendor directory is included wholesale: vendored
        # packages may embed non-Go assets. Host tests, VM tests, fixtures,
        # and examples are outside the packaged CLI's source set.
        goSources =
          fileset.difference
            (fileset.union (fileset.fileFilter (
              file:
              (file.hasExt "go" && !(hasSuffix "_test.go" file.name))
              || file.name == "go.mod"
              || file.name == "go.sum"
              || file.name == "modules.txt"
            ) ./.) (./. + "/vendor"))
            (
              fileset.unions [
                ./test
                ./examples
                ./internal/test
              ]
            );

        testharness = buildGoModule {
          pname = "testharness";
          version = "0.0.0-dev";
          src = fileset.toSource {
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
          inherit testharness;
          default = testharness;
        };

        checks = {
          inherit fmt-check;
        }
        // (
          if pkgs.stdenv.hostPlatform.isLinux then
            filterAttrs (name: _: match "e2e(-.*)?" name != null) (
              pkgs.callPackage ./test/nix {
                inherit goSources testharness;
                root = ./.;
              }
            )
          else
            { }
        );

        formatter = treefmtEval.config.build.wrapper;

        devShells.default = pkgs.mkShell {
          packages =
            with pkgs;
            [
              go
              just
              gofumpt
              gotools
              golines
            ]
            ++ [ treefmtEval.config.build.wrapper ];

          FLAKE_INPUTS = concatStringsSep " " flakeInputs;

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
