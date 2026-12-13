// Package reverse is a distribution-specific script extension.
package reverse

import (
	"context"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"

	"git.tatikoma.dev/corpix/testscript"
)

// Name is the extension's name: the script command it installs.
const Name = "reverse"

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

// An Extension provides the reverse command with its configuration.
type Extension struct {
	cfg Config
}

// New validates cfg and returns the reverse extension.
func New(cfg Config) (*Extension, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Extension{cfg: cfg}, nil
}

// Name returns the extension's name: the script command it installs.
func (e *Extension) Name() string { return Name }

// Install registers the reverse command on the engine.
func (e *Extension) Install(engine *testscript.Engine) error {
	return engine.Register(Name, testscript.Command(
		testharness.CmdUsage{
			Summary: "print the text reversed",
			Args:    "text...",
		},
		testscript.Handlers{Foreground: func(inv *testharness.Invocation) (testharness.Task, error) {
			out := Text(strings.Join(inv.Args, " ")) + e.cfg.Suffix + "\n"
			return func(context.Context) (string, string, error) { return out, "", nil }, nil
		}},
	))
}
