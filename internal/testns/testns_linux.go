//go:build linux

// Package testns runs test binaries and helpers inside disposable user and
// network namespaces, so that namespace switching is exercised by `just check`
// without elevated privileges.
//
// Main re-executes the test binary inside fresh user and network namespaces
// when the current process can neither enter nor create them: a process inside
// its own user namespace holds CAP_SYS_ADMIN there, and because the re-exec
// also switches the network namespace, that namespace is owned by the new user
// namespace and can be re-entered. Where user namespaces are unavailable too,
// the suite runs anyway and the namespace tests skip with the reason.
package testns

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
)

const (
	envInside = "TESTNS_INSIDE"
	envHolder = "TESTNS_HOLDER"
)

// Available reports whether the running test process can enter network
// namespaces. Namespace tests call Require before doing so.
var Available = false

// Main runs m, re-executing inside user and network namespaces when needed.
func Main(m *testing.M) {
	if os.Getenv(envHolder) != "" {
		// Namespace holder: started by Named with a fresh network namespace,
		// it stays alive while its stdin pipe is open.
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	switch {
	case os.Getenv(envInside) != "":
		Available = true
	case canEnter():
		Available = true
	default:
		reexecOrSkip(m)
	}
	os.Exit(m.Run())
}

// Require skips the test unless network namespaces are enterable.
func Require(t testing.TB) {
	t.Helper()
	if !Available {
		t.Skip("network namespaces unavailable: the kernel refused user namespaces and the process lacks CAP_SYS_ADMIN")
	}
}

// Named starts a process holding a fresh network namespace and publishes it as
// name below a new directory, the way ip netns add publishes namespaces below
// /run/netns. The entry is a symlink to the holder's namespace file: opening it
// follows the link, and the holder pins the namespace for the test's lifetime
// without a bind mount.
func Named(t testing.TB, name string) string {
	t.Helper()
	Require(t)
	dir := t.TempDir()
	NamedIn(t, dir, name)
	return dir
}

// NamedIn is Named for an existing directory, so a test can publish several
// namespaces in one namespace directory.
func NamedIn(t testing.TB, dir, name string) {
	t.Helper()
	Require(t)

	holder := exec.Command("/proc/self/exe")
	holder.Env = append(os.Environ(), envHolder+"=1")
	holder.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	pipe, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready := bufio.NewReader(pipe)
	// The write end keeps the holder alive: it blocks reading stdin until this
	// pipe closes. The cleanup closure holds the reference and closes it.
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatalf("start namespace holder: %v", err)
	}
	t.Cleanup(func() {
		stdin.Close()
		holder.Process.Kill()
		holder.Wait()
	})
	// The holder signs on and keeps its stdout open: read the sign-on line, not
	// the stream.
	if line, err := ready.ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("namespace holder: line %q: %v", line, err)
	}
	entry := filepath.Join(dir, name)
	if err := os.Symlink(fmt.Sprintf("/proc/%d/ns/net", holder.Process.Pid), entry); err != nil {
		t.Fatal(err)
	}
}

// canEnter reports whether the process can create a network namespace, which
// is exactly the privilege entering one needs.
func canEnter() bool {
	probe := exec.Command("/proc/self/exe")
	probe.Env = append(os.Environ(), envHolder+"=1")
	probe.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	if err := probe.Start(); err != nil {
		return false
	}
	probe.Process.Kill()
	probe.Wait()
	return true
}

// reexecOrSkip re-executes the test binary inside user and network
// namespaces. If that is refused as well, the suite runs unprivileged and the
// namespace tests skip.
func reexecOrSkip(m *testing.M) {
	exe, err := os.Executable()
	if err != nil {
		exe = "/proc/self/exe"
	}
	inner := exec.Command(exe, os.Args[1:]...)
	inner.Env = append(os.Environ(), envInside+"=1")
	inner.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	inner.Stdin, inner.Stdout, inner.Stderr = os.Stdin, os.Stdout, os.Stderr
	runErr := inner.Run()
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		// The inner run executed the suite: pass its status on and do not run
		// it again from the unprivileged parent.
		os.Exit(exit.ExitCode())
	}
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "testns: re-exec inside user namespaces failed: %v: namespace tests will skip\n", runErr)
		return
	}
	os.Exit(0)
}
