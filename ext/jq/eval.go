package jq

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/itchyny/gojq"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

// An execution is the immutable snapshot one jq invocation evaluates: the
// compiled filter, the snapshotted input, the variable bindings, and the
// output options. Its task reads nothing but its own state and the context it
// is given, so background and foreground execution share one implementation.
type execution struct {
	code       *gojq.Code
	input      *inputStream
	bindings   []binding
	nullInput  bool
	exitStatus bool
	rawOutput  bool
	compact    bool
}

// run evaluates the filter: once with null under --null-input — leaving the
// input sequence to the filter's input functions — and otherwise once per
// snapshotted input value. Results accumulate into the returned stdout;
// halt_error values accumulate into the returned stderr. Errors keep the
// engine's classification: cancellation stays cancellation, malformed input
// and evaluation failures are operation failures, and a failed --exit-status
// assertion is an assertion failure.
func (x *execution) run(ctx context.Context) (string, string, error) {
	x.input.withContext(ctx)
	values, err := x.values(ctx)
	if err != nil {
		return "", "", err
	}
	var out, errOut bytes.Buffer
	var (
		halted    bool
		haltCode  int
		emitted   bool
		lastFalsy bool
	)
	evaluate := func(v any) error {
		iter := x.code.RunWithContext(ctx, v, values...)
		for {
			value, ok := iter.Next()
			if !ok {
				return nil
			}
			if result, isErr := value.(error); isErr {
				if halt, isHalt := result.(*gojq.HaltError); isHalt {
					if v := halt.Value(); v != nil {
						writeHaltValue(&errOut, v)
					}
					halted, haltCode = true, halt.ExitCode()
					return nil
				}
				return result
			}
			if err := formatValue(&out, value, x.rawOutput, x.compact); err != nil {
				return err
			}
			emitted, lastFalsy = true, value == nil || value == false
		}
	}
	if x.nullInput {
		if err := evaluate(nil); err != nil {
			return out.String(), errOut.String(), classified(ctx, err)
		}
	} else {
		for {
			if err := ctx.Err(); err != nil {
				return out.String(), errOut.String(), err
			}
			value, ok := x.input.Next()
			if !ok {
				break
			}
			if result, isErr := value.(error); isErr {
				return out.String(), errOut.String(), classified(ctx, result)
			}
			if err := evaluate(value); err != nil {
				return out.String(), errOut.String(), classified(ctx, err)
			}
			if halted {
				// halt ends the whole invocation, including the outer input
				// loop, exactly as the jq command does.
				break
			}
		}
	}
	switch {
	case halted && haltCode != 0:
		return out.String(), errOut.String(), testscript.OperationFailed(
			errors.Errorf("jq: halt with exit code %d", haltCode),
		)
	case halted:
	case x.exitStatus && !emitted:
		return out.String(), errOut.String(), testscript.Assertion(errors.New("no result to assert"))
	case x.exitStatus && lastFalsy:
		return out.String(), errOut.String(), testscript.Assertion(errors.New("the final result was false or null"))
	}
	return out.String(), errOut.String(), nil
}

// classified keeps cancellation and deadline errors in their engine form and
// classifies every other evaluation failure as an operation failure.
func classified(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return testscript.OperationFailed(err)
}

// values resolves the variable values in binding order. --slurpfile contents
// decode here, under the evaluation context, so an empty file binds an empty
// array and malformed data is an operation failure.
func (x *execution) values(ctx context.Context) ([]any, error) {
	values := make([]any, 0, len(x.bindings))
	for _, binding := range x.bindings {
		switch binding.kind {
		case "arg":
			values = append(values, binding.value)
		case "argjson":
			values = append(values, binding.decoded)
		case "rawfile":
			values = append(values, string(binding.data))
		case "slurpfile":
			decoded, err := decodeStream(ctx, binding.data, binding.name)
			if err != nil {
				return nil, err
			}
			values = append(values, decoded)
		}
	}
	return values, nil
}

// decodeStream decodes every JSON value in the snapshotted slurpfile
// contents, checking cancellation between values.
func decodeStream(ctx context.Context, data []byte, name string) ([]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	values := []any{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var value any
		if err := dec.Decode(&value); err != nil {
			if err == io.EOF {
				return values, nil
			}
			return nil, testscript.OperationFailed(errors.Errorf("invalid JSON in slurpfile $%s: %w", name, err))
		}
		values = append(values, value)
	}
}

// formatValue serializes one result. Raw strings are written as-is under
// --raw-output; everything else is encoded by gojq.Marshal — jq-flavored
// escaping, number formatting, and sorted keys — compact under --compact-output
// and indented by two spaces otherwise, like the jq command's default. Every
// result ends with a newline.
func formatValue(out *bytes.Buffer, value any, raw, compact bool) error {
	if raw {
		if s, ok := value.(string); ok {
			out.WriteString(s)
			out.WriteByte('\n')
			return nil
		}
	}
	data, err := gojq.Marshal(value)
	if err != nil {
		return err
	}
	if compact {
		out.Write(data)
	} else if err := json.Indent(out, data, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	return nil
}

// writeHaltValue writes a halt_error value to the diagnostics stream: strings
// raw, everything else as compact JSON, exactly as the jq command writes them.
func writeHaltValue(out *bytes.Buffer, value any) {
	if s, ok := value.(string); ok {
		out.WriteString(s)
		return
	}
	if data, err := gojq.Marshal(value); err == nil {
		out.Write(data)
	}
}
