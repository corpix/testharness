{
  lib,
  pkgs,
  testers,
  testharness,
  e2eSuite,
}:
testers.nixosTest {
  name = "e2e";
  globalTimeout = 600;

  # The machine carries the system under test and its runtime dependency: the
  # suite verifies the packaged CLI through a real PATH. The suite binary
  # itself is invoked from the store, off the machine's PATH.
  nodes.machine = { pkgs, ... }: {
    environment.systemPackages = [
      pkgs.iproute2
      testharness
    ];
  };

  testScript = ''
    machine.wait_for_unit("multi-user.target")
    machine.succeed(
      "TESTHARNESS_E2E=1 ${lib.getExe e2eSuite} -test.v -test.timeout=300s"
    )
  '';
}
