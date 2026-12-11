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
  # itself is invoked from the store, off the machine's PATH. The VM is
  # headless: the serial console is the primary console, so the suite's
  # console-streamed transcript reaches the build log.
  nodes.machine = { pkgs, ... }: {
    virtualisation.graphics = false;
    environment.systemPackages = [
      pkgs.iproute2
      testharness
    ];
  };

  testScript = ''
    machine.wait_for_unit("multi-user.target")
    # The suite streams on the console, so a green run leaves its transcript
    # in the build log: succeed captures nothing, and the console is where
    # the transcript is read. Strict mode fails on missing prerequisites —
    # in the VM the environment is part of the test.
    machine.succeed(
      "TESTHARNESS_MODE=strict ${lib.getExe e2eSuite} -test.v -test.timeout=300s > /dev/console 2>&1"
    )
  '';
}
