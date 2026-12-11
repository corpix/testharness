// Package reverse is a distribution-specific script extension.
package reverse

import (
	"context"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
)

type Config struct {
	Suffix string `yaml:"suffix" default:"" description:"String appended to reversed text." pattern:"^[^\\r\\n]*$"`
}

func (c Config) Validate() error {
	if strings.ContainsAny(c.Suffix, "\r\n") {
		return errors.New("reverse.suffix must fit on one line")
	}
	return nil
}

func Text(text string) string {
	runes := []rune(text)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

func Command(cfg Config) testharness.Cmd {
	return testscript.Command(
		testharness.CmdUsage{Summary: "print the text reversed", Args: "text..."},
		func(inv *testharness.Invocation) (testharness.Task, error) {
			out := Text(strings.Join(inv.Args, " ")) + cfg.Suffix + "\n"
			return func(context.Context) (string, string, error) { return out, "", nil }, nil
		})
}
