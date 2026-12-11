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

  # The machine carries the suite's runtime dependency: iproute2 provides the
  # namespace tooling the fixtures drive. The binary under test is passed to
  # the suite directly, and the VM is headless so the serial console is the
  # primary console — the suite's transcript streams to the build log.
  nodes.machine = { pkgs, ... }: {
    virtualisation.graphics = false;
    environment.systemPackages = [
      pkgs.iproute2
    ];
  };

  testScript = ''
    machine.wait_for_unit("multi-user.target")
    machine.succeed(
      "${lib.getExe e2eSuite} -test.v -test.timeout=300s -testharness ${testharness}/bin/testharness > /dev/console 2>&1"
    )
  '';
}
