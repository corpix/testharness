package testharness

import (
	"io"
	"runtime/debug"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// A Run describes one script execution.
type Run struct {
	// Name labels the script in diagnostics and transcripts. It defaults to
	// "script".
	Name string

	// Script is the archive to execute.
	Script *Archive

	// Workdir is the directory the script starts in. It must exist; RunScript
	// neither creates nor removes it.
	Workdir string

	// Environ is the initial environment, in the form "key=value". Nil means
	// the process environment. WORK is set to Workdir.
	Environ []string

	// Log receives the script and teardown transcript. Nil discards it.
	Log io.Writer

	// FailuresOnly omits the transcript of successful sections and teardown.
	FailuresOnly bool
}

func runPhase(result *error, name, phase string, fn func() error) {
	*result = errors.Errorf("%s: %s goroutine exited without returning", name, phase)
	defer func() {
		if r := recover(); r != nil {
			*result = errors.Errorf("%s: %s panic: %v\n%s", name, phase, r, debug.Stack())
		}
	}()
	*result = fn()
}
