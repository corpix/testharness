package jq

import (
	"context"

	"git.tatikoma.dev/corpix/atlas/errors"
	"github.com/itchyny/gojq"

	"git.tatikoma.dev/corpix/testscript"
)

// Matcher compiles one jq expression for the match command's --jq mode: a
// case pattern is a filter, and the matched value is the filter's complete
// JSON input. Compiling parses and compiles the expression; a malformed or
// uncompilable filter yields an error the match command reports as a usage
// failure naming the pattern's written location.
//
// Evaluation decodes exactly one JSON value from the matched value —
// objects, arrays, strings, numbers with their input precision, booleans,
// and null — and requires the filter to produce exactly one boolean result:
// true matches, false does not. No result, more than one result, a
// non-boolean result, malformed input, and runtime errors are evaluation
// failures, which the match command reports as operation failures located
// at the pattern; they are never non-matches. The filter runs through
// github.com/itchyny/gojq with no variables, no input functions, no module
// loading, and no environment access, and it honors the supplied context.
func Matcher(pattern string) (testscript.Predicate, error) {
	query, err := gojq.Parse(pattern)
	if err != nil {
		return nil, filterError("", "parse", err)
	}
	code, err := gojq.Compile(query)
	if err != nil {
		return nil, filterError("", "compile", err)
	}
	return func(ctx context.Context, value string) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		input, err := decodeOneJSON(value, "the match value")
		if err != nil {
			return false, errors.Wrap(err, "jq")
		}
		iter := code.RunWithContext(ctx, input)
		result, ok := iter.Next()
		if !ok {
			return false, errors.New("jq: the filter produced no result")
		}
		if err, isErr := result.(error); isErr {
			return false, err
		}
		decision, ok := result.(bool)
		if !ok {
			return false, errors.Errorf("jq: expected a boolean but got: %s", gojq.TypeOf(result))
		}
		// Consume the next result so a trailing value or runtime error
		// cannot hide behind the first.
		next, ok := iter.Next()
		if ok {
			if err, isErr := next.(error); isErr {
				return false, err
			}
			return false, errors.New("jq: the filter produced more than one result")
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return decision, nil
	}, nil
}
