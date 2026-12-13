package jq

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// A binding is one variable binding supplied through --arg, --argjson,
// --slurpfile, or --rawfile. Bindings keep declaration order: the values
// handed to the compiled filter follow the same order as the names.
type binding struct {
	kind    string // "arg", "argjson", "slurpfile", or "rawfile"
	name    string // the variable name, without the $ prefix
	value   string // the --arg or --argjson text; the file path otherwise
	data    []byte // the snapshotted slurpfile or rawfile contents
	decoded any    // the decoded --argjson value
}

// Options is the parsed and validated jq command line: the filter, the output
// and input selector flags, the input files, and the variable bindings.
type options struct {
	filter      string
	filterFile  string
	hasFromFile bool
	fromFile    string

	exitStatus bool
	rawOutput  bool
	compact    bool
	slurp      bool
	nullInput  bool
	rawInput   bool
	stderrIn   bool

	files    []string
	bindings []binding
}

// varNames returns the bound variable names in gojq's $-prefixed form, in
// declaration order.
func (o *options) varNames() []string {
	names := make([]string, 0, len(o.bindings))
	for _, binding := range o.bindings {
		names = append(names, "$"+binding.name)
	}
	return names
}

// parseArgs parses the jq command line: options precede the filter, and the
// positional arguments after the filter name the input files. Combined short
// boolean options, --name=value for single-argument options, and the --
// terminator follow ordinary command-line conventions. Every malformed form
// is an error the command reports as a usage failure.
func parseArgs(args []string) (*options, error) {
	o := &options{}
	names := map[string]bool{}
	var positional []string
	terminated := false
	for i := 0; i < len(args); {
		arg := args[i]
		i++
		if terminated || arg == "-" || !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		if arg == "--" {
			terminated = true
			continue
		}
		if strings.HasPrefix(arg, "--") {
			if err := parseLong(o, arg, args, &i, names); err != nil {
				return nil, err
			}
			continue
		}
		if err := parseShort(o, arg, args, &i, names); err != nil {
			return nil, err
		}
	}
	if o.hasFromFile {
		o.filterFile = o.fromFile
		o.files = positional
	} else {
		if len(positional) == 0 {
			return nil, errors.New("missing FILTER (write . for the identity filter, or supply --from-file)")
		}
		o.filter = strings.TrimSpace(positional[0])
		o.files = positional[1:]
	}
	dashes := 0
	for _, name := range o.files {
		if name == "-" {
			dashes++
		}
	}
	if dashes > 1 {
		return nil, errors.New("at most one - input is allowed")
	}
	if o.stderrIn && len(o.files) > 0 {
		return nil, errors.New("--stderr cannot be combined with input files")
	}
	return o, nil
}

// parseLong handles one --option. Boolean options reject inline values;
// --from-file accepts --from-file=FILE; the two-argument binding options
// always take NAME and VALUE as separate arguments.
func parseLong(o *options, arg string, args []string, i *int, names map[string]bool) error {
	name, inline, hasInline := strings.Cut(arg[2:], "=")
	switch name {
	case "exit-status", "raw-output", "compact-output", "slurp", "null-input", "raw-input", "stderr":
		if hasInline {
			return errors.Errorf("--%s does not take a value", name)
		}
		switch name {
		case "exit-status":
			o.exitStatus = true
		case "raw-output":
			o.rawOutput = true
		case "compact-output":
			o.compact = true
		case "slurp":
			o.slurp = true
		case "null-input":
			o.nullInput = true
		case "raw-input":
			o.rawInput = true
		case "stderr":
			o.stderrIn = true
		}
		return nil
	case "from-file":
		if o.hasFromFile {
			return errors.New("duplicate --from-file")
		}
		value, err := flagValue("--from-file", inline, hasInline, args, i)
		if err != nil {
			return err
		}
		o.hasFromFile, o.fromFile = true, value
		return nil
	case "arg", "argjson", "slurpfile", "rawfile":
		if hasInline {
			return errors.Errorf("--%s takes a NAME and a VALUE as separate arguments", name)
		}
		if *i+1 >= len(args) {
			return errors.Errorf("%s requires a variable name and a value", arg)
		}
		varName, value := args[*i], args[*i+1]
		*i += 2
		return o.addBinding(name, varName, value, names)
	default:
		return errors.Errorf("unknown option --%s", name)
	}
}

// parseShort handles one cluster of short options: boolean letters combine,
// and a trailing f takes the rest of the cluster or the next argument as the
// filter file path.
func parseShort(o *options, arg string, args []string, i *int, names map[string]bool) error {
	for j := 1; j < len(arg); j++ {
		switch arg[j] {
		case 'e':
			o.exitStatus = true
		case 'r':
			o.rawOutput = true
		case 'c':
			o.compact = true
		case 's':
			o.slurp = true
		case 'n':
			o.nullInput = true
		case 'R':
			o.rawInput = true
		case 'f':
			if o.hasFromFile {
				return errors.New("duplicate --from-file")
			}
			if rest := arg[j+1:]; rest != "" {
				o.fromFile = rest
			} else {
				value, err := flagValue("-f", "", false, args, i)
				if err != nil {
					return err
				}
				o.fromFile = value
			}
			o.hasFromFile = true
			return nil
		default:
			return errors.Errorf("unknown option -%c", arg[j])
		}
	}
	return nil
}

// flagValue resolves the value of a single-argument option: an inline
// --option=value, or the next argument. Empty values are rejected: the
// filter file path is never empty.
func flagValue(name, inline string, hasInline bool, args []string, i *int) (string, error) {
	if hasInline {
		if inline == "" {
			return "", errors.Errorf("%s requires a nonempty value", name)
		}
		return inline, nil
	}
	if *i >= len(args) {
		return "", errors.Errorf("%s requires a value", name)
	}
	value := args[*i]
	*i++
	if value == "" {
		return "", errors.Errorf("%s requires a nonempty value", name)
	}
	return value, nil
}

// addBinding records one variable binding. Names are validated once here and
// must be unique across all binding options; --argjson values are decoded
// immediately so malformed JSON is a usage failure.
func (o *options) addBinding(kind, name, value string, names map[string]bool) error {
	if !validVarName(name) {
		return errors.Errorf("invalid variable name %q", name)
	}
	if names[name] {
		return errors.Errorf("duplicate variable name %q", name)
	}
	names[name] = true
	binding := binding{kind: kind, name: name, value: value}
	if kind == "argjson" {
		decoded, err := decodeOneJSON(value, "--argjson "+name)
		if err != nil {
			return err
		}
		binding.decoded = decoded
	}
	o.bindings = append(o.bindings, binding)
	return nil
}

// validVarName reports whether name can be bound through --arg and friends:
// ASCII letters, digits, and underscores, not starting with a digit.
func validVarName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// decodeOneJSON decodes exactly one complete JSON value: malformed JSON and
// trailing content are both rejected.
func decodeOneJSON(text, flag string) (any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, errors.Errorf("%s requires one JSON value: %w", flag, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.Errorf("%s accepts only one JSON value", flag)
	}
	return value, nil
}
