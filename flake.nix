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
          just
          go
          mkShell
          testers
          ;
        e2eTest = buildGoModule {
          name = "ns-e2e-test";
          src = ./.;
          # updated whenever the dependency set changes; a mismatching build
          # reports the expected hash
          vendorHash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=";
          buildPhase = ''
            runHook preBuild
            go build -o testharness ./cmd/testharness
            go test -c -tags=e2e -o ns-e2e-test ./e2e
            runHook postBuild
          '';
          installPhase = ''
            runHook preInstall
            install -Dm555 testharness $out/bin/testharness
            install -Dm555 ns-e2e-test $out/bin/ns-e2e-test
            runHook postInstall
          '';
        };
      in
      {
        checks =
          if pkgs.stdenv.hostPlatform.isLinux then
            {
              # real named namespaces through iproute2, run as root in a VM:
              # `just test-e2e` builds and runs every *-e2e check
              ns-e2e = pkgs.testers.nixosTest {
                name = "ns-e2e";
                nodes.machine = { pkgs, ... }: {
                  environment.systemPackages = [
                    pkgs.iproute2
                    e2eTest
                  ];
                };
                testScript = ''
                  machine.succeed("ns-e2e-test -test.timeout=300s")
                '';
              };
            }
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
