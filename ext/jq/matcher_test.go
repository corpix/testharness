// The match --jq contract: value types and numeric precision, evaluation
// failures that never pass as non-matches, compile errors, side-effect
// isolation, and cancellation — through the standard toolbox and the
// public matcher API.

package jq_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext/jq"

	"git.tatikoma.dev/corpix/testscript"
)

// TestMatcherValueTypes pins the input contract: the matched value is the
// filter's complete JSON input, and every JSON value type evaluates to a
// boolean decision.
func TestMatcherValueTypes(t *testing.T) {
	app := appFor(t)
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(`match '{"state":"ready","peers":3}' do
    case --jq '.state == "ready" and .peers > 0' do
        echo operational
    end
    default do
        exec false
    end
end
stdout '^operational$'

match '[1,2,3]' do
    case --jq 'length == 3' do
        echo array
    end
end
stdout '^array$'

match '"wg0"' do
    case --jq 'startswith("wg")' do
        echo string
    end
end
stdout '^string$'

match '1500' do
    case --jq '. == 1500' do
        echo number
    end
end
stdout '^number$'

match 'false' do
    case --jq '. == false' do
        echo boolean
    end
end
stdout '^boolean$'

match 'null' do
    case --jq '. == null' do
        echo null
    end
end
stdout '^null$'
`)})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestMatcherNumericPrecision pins that numbers keep their input precision:
// an integer beyond float64 exactness still compares exactly.
func TestMatcherNumericPrecision(t *testing.T) {
	app := appFor(t)
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(`match '9007199254740993' do
    case --jq '. > 9007199254740992' do
        echo precise
    end
end
stdout '^precise$'
`)})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestMatcherEvaluationFailures pins that everything but exactly one
// boolean result is an evaluation failure: an operation failure located at
// the pattern, never a non-match.
func TestMatcherEvaluationFailures(t *testing.T) {
	app := appFor(t)
	for _, tc := range []struct {
		name, value, filter, wantErr string
	}{
		{"null result", "{}", ".a", "expected a boolean but got: null"},
		{"string result", `{"s":"x"}`, ".s", "expected a boolean but got: string"},
		{"number result", `{"n":1}`, ".n", "expected a boolean but got: number"},
		{"array result", "[1]", ".", "expected a boolean but got: array"},
		{"object result", `{"o":{}}`, ".o", "expected a boolean but got: object"},
		{"no result", "1", "empty", "produced no result"},
		{"two results", "1", "true, false", "produced more than one result"},
		{"runtime error", "1", `error("boom")`, "boom"},
		{"runtime error after a match", "1", `true, error("late")`, "late"},
		{"malformed input", "not-json", "true", "requires one JSON value"},
		{"empty input", "", "true", "requires one JSON value"},
		{"multiple inputs", "{} {}", "true", "accepts only one JSON value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "match '" + tc.value + "' do\n    case --jq '" + tc.filter + "' do\n    end\nend\n"
			log, err := execute(t, app, &testharness.Archive{Comment: []byte(script)})
			if err == nil || !errors.Is(err, testscript.ErrOperation) {
				t.Fatalf("error = %v; want an operation failure\n%s", err, log)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v; want it to contain %q", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), "script:2:") {
				t.Errorf("error = %v; want the pattern's location", err)
			}
		})
	}
}

// TestMatcherCompileErrors pins that a malformed or uncompilable filter is
// a usage failure — terminal under ! too — named at the pattern.
func TestMatcherCompileErrors(t *testing.T) {
	app := appFor(t)
	for _, tc := range []struct{ name, filter, wantErr string }{
		{"syntax error", ".state ==", "parse filter"},
		{"undefined function", `.x | missing_fn`, "compile filter"},
		{"unbound variable", "$undefined", "compile filter"},
		{"module import", `import "m" as m; .`, "compile filter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "match '1' do\n    case --jq '" + tc.filter + "' do\n    end\nend\n"
			log, err := execute(t, app, &testharness.Archive{Comment: []byte(script)})
			if err == nil || !errors.Is(err, testscript.ErrUsage) {
				t.Fatalf("error = %v; want a terminal usage failure\n%s", err, log)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v; want it to contain %q", err, tc.wantErr)
			}
		})
	}

	// A negated match does not absorb the compile error.
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(
		"! match '1' do\ncase --jq '.[' do\nend\nend\n")})
	if err == nil || !errors.Is(err, testscript.ErrUsage) {
		t.Fatalf("error = %v; want the usage failure reported under !\n%s", err, log)
	}
}

// TestMatcherToleratedEvaluationFailure pins that the "?" prefix tolerates
// the classified evaluation failure, unlike the terminal compile error.
func TestMatcherToleratedEvaluationFailure(t *testing.T) {
	app := appFor(t)
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(
		"? match '1' do\ncase --jq '.a' do\nend\nend\n")})
	if err != nil {
		t.Fatalf("tolerated evaluation failure: %v\n%s", err, log)
	}
}

// TestMatcherComposesWithExact pins the mixed-mode selection: the jq
// predicate of a case the exact mode preempts compiles but never evaluates.
func TestMatcherComposesWithExact(t *testing.T) {
	app := appFor(t)
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(`match unavailable do
    case unavailable do
        echo exact
    end
    case --jq '.state == "ready"' do
        echo unreachable
    end
end
stdout '^exact$'
`)})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestMatcherSideEffectIsolation pins that the matcher reads no interpreter
// state: a non-matching selection preserves both captured streams, and the
// filter sees no process environment.
func TestMatcherSideEffectIsolation(t *testing.T) {
	app := appFor(t)
	log, err := execute(t, app, &testharness.Archive{Comment: []byte(`echo kept
match '{"ready":true}' do
    case --jq '.ready == false' do
        echo unreachable
    end
end
stdout '^kept$'
stderr '^$'

match '{}' do
    case --jq '$ENV == {}' do
        echo no-env
    end
end
stdout '^no-env$'
`)})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestMatcherSpentContext pins that the matcher honors its context before
// any work: an already-canceled context reaches the caller in engine form.
func TestMatcherSpentContext(t *testing.T) {
	pred, err := jq.Matcher(".ready")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pred(ctx, `{"ready":true}`); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v; want the context outcome", err)
	}
}

// TestMatcherCancellationDuringEvaluation proves that cancellation reaches
// the evaluation itself: the filter never terminates naturally, so the run
// can only end when gojq observes its context.
func TestMatcherCancellationDuringEvaluation(t *testing.T) {
	app := appFor(t)
	script := `match '{"ready":true}' do
    case --jq 'def forever: forever; forever' do
        echo unreachable
    end
end
`
	var log strings.Builder
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := app.RunScript(ctx, &testharness.Run{
		Script: &testharness.Archive{Comment: []byte(script)}, Workdir: t.TempDir(), Log: &log,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v; want the run deadline\n%s", err, &log)
	}
}

// TestMatcherUnregistered pins that unregistering the matcher removes the
// mode when the engine materializes.
func TestMatcherUnregistered(t *testing.T) {
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	app.Extensions().MustUnregisterMatcher(jq.Name)
	if names := app.Extensions().MatcherNames(); len(names) != 0 {
		t.Errorf("MatcherNames = %v; want none", names)
	}
	var log strings.Builder
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err = app.RunScript(ctx, &testharness.Run{
		Script: &testharness.Archive{Comment: []byte(
			"match '1' do\ncase --jq '. == 1' do\nend\nend\n")},
		Workdir: t.TempDir(), Log: &log,
	})
	if err == nil || !strings.Contains(err.Error(), `unknown option "--jq"`) {
		t.Fatalf("error = %v; want the unknown-option rejection\n%s", err, &log)
	}
}
