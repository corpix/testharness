package net

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// Adds the output of stderr to exec.ExitError
type FirewallIPTablesError struct {
	cmd exec.Cmd
	msg string
	exec.ExitError
}

func (e *FirewallIPTablesError) ExitStatus() int {
	return e.Sys().(syscall.WaitStatus).ExitStatus()
}

func (e *FirewallIPTablesError) Error() string {
	return fmt.Sprintf(
		"running %v: exit status %v: %v",
		e.cmd.Args, e.ExitStatus(), e.msg,
	)
}

// IsNotExist returns true if the error is due to the chain or rule not existing
func (e *FirewallIPTablesError) IsNotExist() bool {
	for _, str := range iptablesNotExistPatterns {
		if strings.Contains(e.msg, str) {
			return true
		}
	}
	return false
}

var iptablesNotExistPatterns = []string{
	"Bad rule (does a matching rule exist in that chain?).\n",
	"No chain/target/match by that name.\n",
	"No such file or directory",
	"does not exist",
}
