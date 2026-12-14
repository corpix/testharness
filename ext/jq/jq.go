// Package jq provides the jq script command: it evaluates jq filters over
// JSON values decoded from files or from the script's captured output, and
// returns every result through the normal task capture.
//
// Without an explicit source the command consumes the captured stdout the
// previous command left behind — or the captured stderr under --stderr — and
// its own results become the new captured stdout, so structured assertions
// compose with exec, grpc, and other jq commands. Evaluation runs through
// github.com/itchyny/gojq: one compiled filter per invocation, cancellation
// through the evaluation context, and numbers that keep their input
// precision. Background statements bind their initiation: inputs, files, and
// filter contents are snapshotted synchronously, and the task evaluates the
// snapshot without touching interpreter state.
//
// The package also provides [Matcher], which compiles a jq expression into
// a match command predicate: registered through the extension registry, it
// lets match --jq branch on a captured value as complete JSON input.
package jq

import (
	"os"

	"git.tatikoma.dev/corpix/atlas/errors"
	"github.com/itchyny/gojq"

	"git.tatikoma.dev/corpix/testscript"
)

// Name is the extension's name: the script command it installs.
const Name = "jq"

// An Extension provides the jq script command. The command surface is fixed:
// the extension carries no configuration and is immutable.
type Extension struct{}

// New returns the jq extension.
func New() *Extension { return &Extension{} }

// Name returns the extension's name: the script command it installs.
func (*Extension) Name() string { return Name }

// Install registers the jq command on the engine.
func (e *Extension) Install(engine *testscript.Engine) error {
	return engine.Register(Name, e.command())
}

// command returns the jq script command: it parses the invocation, snapshots
// every input the evaluation needs, and returns a task that evaluates the
// filter without touching interpreter state.
func (e *Extension) command() testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{
		Summary: "evaluate a jq filter over JSON input",
		Args:    "[OPTIONS] FILTER [FILE...]",
		Detail: []string{
			"Evaluates FILTER once per input value and emits each result as JSON on stdout, replacing the captured stdout. Without input files or --stderr the current captured stdout is the input; --stderr selects the captured stderr instead.",
			"-e (--exit-status) asserts the final result with jq truthiness: false, null, and no result fail, while zero, the empty string, and empty containers succeed. -r (--raw-output) writes strings without JSON encoding. -c (--compact-output) omits pretty printing. -s (--slurp) combines all input values into one array. -n (--null-input) evaluates the filter exactly once with null and does not consume captured output. -R (--raw-input) reads each line as text; -Rs reads the whole input as one string. -f (--from-file) reads the filter from a file, replacing the positional filter.",
			"--arg NAME VALUE binds a string, --argjson NAME JSON a JSON value, --slurpfile NAME FILE an array of the file's JSON values, and --rawfile NAME FILE the file contents as one string. Names must be unique and valid; the process environment is never exposed: env and $ENV are always empty.",
			"Input files are ordinary regular files read when the command starts; - names the captured stdout, at most one - is allowed, and the process's stdin is never read. Named pipes, devices, sockets, and directories are rejected before being opened, so a special file cannot block the interpreter. Background execution uses the snapshotted input: later commands that change captured output, files, or the working directory do not affect a started jq.",
			"Numbers keep their input precision, including large integers. input and inputs consume the remaining values of the same input sequence the command itself reads. halt stops the command successfully; halt_error writes its value to stderr and fails the command unless its exit code is zero.",
			"Invalid options, filters, and variable bindings are usage errors; unreadable files, malformed JSON, and evaluation errors are operation failures. Filters evaluate through github.com/itchyny/gojq: jq modules, environment access, and the debug, stderr, input_filename, and $ARGS built-ins are not available.",
		},
	}, testscript.Both(e.run))
}

// run validates the invocation form, resolves the filter and every input and
// variable file against the script's current working directory, snapshots the
// selected capture, and returns an immutable evaluation task. Reading the
// capture here — before the task replaces it — is what makes background
// statements bind their initiation.
func (e *Extension) run(inv *testscript.Invocation) (testscript.Task, error) {
	opts, err := parseArgs(inv.Args)
	if err != nil {
		return nil, testscript.Usage(err)
	}
	if opts.hasFromFile {
		data, err := e.readRegularFile(inv.State, opts.fromFile, "filter file")
		if err != nil {
			return nil, err
		}
		opts.filterFile, opts.filter = opts.fromFile, string(data)
	}
	for i := range opts.bindings {
		binding := &opts.bindings[i]
		if binding.kind != "slurpfile" && binding.kind != "rawfile" {
			continue
		}
		data, err := e.readRegularFile(inv.State, binding.value, binding.kind)
		if err != nil {
			return nil, err
		}
		binding.data = data
	}
	input, err := e.snapshot(inv, opts)
	if err != nil {
		return nil, err
	}
	query, err := gojq.Parse(opts.filter)
	if err != nil {
		return nil, testscript.Usage(filterError(opts.filterFile, "parse", err))
	}
	code, err := gojq.Compile(query,
		gojq.WithVariables(opts.varNames()),
		gojq.WithInputIter(input),
	)
	if err != nil {
		return nil, testscript.Usage(filterError(opts.filterFile, "compile", err))
	}
	x := &execution{
		code:       code,
		input:      input,
		bindings:   opts.bindings,
		nullInput:  opts.nullInput,
		exitStatus: opts.exitStatus,
		rawOutput:  opts.rawOutput,
		compact:    opts.compact,
	}
	return x.run, nil
}

// snapshot reads the selected input sources: the captured stdout, the
// captured stderr under --stderr, and every named file, in the order the
// command lists them. The result is an immutable iterator over the snapshot;
// the process's stdin is never read.
func (e *Extension) snapshot(inv *testscript.Invocation, opts *options) (*inputStream, error) {
	input := &inputStream{raw: opts.rawInput, slurp: opts.slurp}
	explicit := len(opts.files) > 0 || opts.stderrIn
	if !explicit && !opts.nullInput {
		input.sources = append(input.sources, namedBytes{name: "<stdout>", data: []byte(inv.State.Stdout())})
	}
	for _, name := range opts.files {
		var data []byte
		if name == "-" {
			data = []byte(inv.State.Stdout())
		} else {
			read, err := e.readRegularFile(inv.State, name, "input file")
			if err != nil {
				return nil, err
			}
			data = read
		}
		input.sources = append(input.sources, namedBytes{name: name, data: data})
	}
	if opts.stderrIn {
		input.sources = append(input.sources, namedBytes{name: "<stderr>", data: []byte(inv.State.Stderr())})
	}
	return input, nil
}

// readRegularFile reads one ordinary file. Named pipes, devices, sockets, and
// directories are outside the input contract: they are rejected as a usage
// failure after the stat and before the open, so a special file a writer
// would only satisfy later cannot block the interpreter during synchronous
// initiation. A missing or unreadable file stays an operation failure.
func (e *Extension) readRegularFile(state *testscript.State, name, what string) ([]byte, error) {
	path := state.Path(name)
	info, err := os.Stat(path)
	if err != nil {
		return nil, testscript.OperationFailed(errors.Wrapf(err, "read %s %s", what, name))
	}
	if !info.Mode().IsRegular() {
		return nil, testscript.Usage(errors.Errorf("%s %q is not a regular file", what, name))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, testscript.OperationFailed(errors.Wrapf(err, "read %s %s", what, name))
	}
	return data, nil
}

// filterError names the filter source in a parse or compilation diagnostic.
func filterError(file, stage string, err error) error {
	if file != "" {
		return errors.Errorf("%s filter file %s: %w", stage, file, err)
	}
	return errors.Errorf("%s filter: %w", stage, err)
}
