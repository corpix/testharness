// Command testharness runs testscript programs extended for infrastructure
// testing. It is a thin wrapper around the testharness application: custom
// distributions are built the same way, with their own registrations.
package main

import (
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/cli"
)

func main() {
	cli.New(cli.Options[testharness.Config]{}).Main()
}
