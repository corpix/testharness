package jq

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// namedBytes is one immutable input source: the file or captured stream as it
// was when the command started, with the name diagnostics use.
type namedBytes struct {
	name string
	data []byte
}

// An inputStream iterates the snapshotted input sources. It implements
// gojq.Iter: the outer evaluation loop and the filter's input and inputs
// functions consume the same sequence, so a value the filter reads is never
// evaluated a second time by the outer loop. It is not safe for concurrent
// use; one evaluation task owns it.
type inputStream struct {
	sources []namedBytes
	raw     bool
	slurp   bool
	ctx     context.Context

	file   int // the source being consumed
	pos    int // the next unread byte of the current raw source
	dec    *json.Decoder
	failed bool // a malformed source ended the stream
	spent  bool // a one-shot slurp iterator was consumed
}

// withContext attaches the evaluation context: cancellation is observed while
// consuming input, including through the filter's input functions. The task
// calls it before any consumption; one goroutine owns the stream.
func (s *inputStream) withContext(ctx context.Context) { s.ctx = ctx }

// Next returns the next input value. Malformed JSON and cancellation are
// returned as error values, mirroring gojq's iterator contract, and finish
// the stream.
func (s *inputStream) Next() (any, bool) {
	if s.failed || s.spent {
		return nil, false
	}
	if err := s.ctx.Err(); err != nil {
		s.failed = true
		return err, true
	}
	switch {
	case s.slurp && s.raw:
		value := s.rawAll()
		s.spent = true
		return value, true
	case s.slurp:
		value, ok := s.jsonAll()
		s.spent = true
		return value, ok
	case s.raw:
		return s.nextLine()
	default:
		return s.nextJSON()
	}
}

// rawAll joins the complete contents of every source into one string,
// preserving line endings; empty input yields the empty string.
func (s *inputStream) rawAll() string {
	var total []byte
	for _, source := range s.sources {
		total = append(total, source.data...)
	}
	s.sources = nil
	return string(total)
}

// jsonAll collects every JSON value across the sources into one array; empty
// input yields an empty, non-nil array.
func (s *inputStream) jsonAll() (any, bool) {
	values := []any{}
	for {
		if err := s.ctx.Err(); err != nil {
			s.failed = true
			return err, true
		}
		value, ok := s.nextJSON()
		if !ok {
			return values, true
		}
		if err, isErr := value.(error); isErr {
			return err, true
		}
		values = append(values, value)
	}
}

// nextLine returns the next line of the current source: the bytes before the
// next newline, with the newline dropped and carriage returns preserved. A
// trailing newline does not create an additional empty line, and empty lines
// in the middle are preserved. Lines have no length limit.
func (s *inputStream) nextLine() (any, bool) {
	for s.file < len(s.sources) {
		data := s.sources[s.file].data
		if idx := bytes.IndexByte(data[s.pos:], '\n'); idx >= 0 {
			line := string(data[s.pos : s.pos+idx])
			s.pos += idx + 1
			return line, true
		}
		rest := string(data[s.pos:])
		s.file++
		s.pos = 0
		if rest != "" {
			return rest, true
		}
	}
	return nil, false
}

// nextJSON decodes the next whitespace-separated JSON value of the current
// source with exact number preservation. An exhausted source advances to the
// next one; malformed JSON is returned as an error value that names the
// source and finishes the stream.
func (s *inputStream) nextJSON() (any, bool) {
	for {
		if s.dec == nil {
			if s.file >= len(s.sources) {
				return nil, false
			}
			dec := json.NewDecoder(bytes.NewReader(s.sources[s.file].data))
			dec.UseNumber()
			s.dec = dec
		}
		var value any
		err := s.dec.Decode(&value)
		if err == nil {
			return value, true
		}
		name := s.sources[s.file].name
		s.dec = nil
		s.file++
		s.pos = 0
		if err == io.EOF {
			continue
		}
		s.failed = true
		return errors.Errorf("invalid JSON in %s: %w", name, err), true
	}
}
