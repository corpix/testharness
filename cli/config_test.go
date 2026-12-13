package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/cli"
)

func TestConfigSelection(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	write(t, "alternate.yaml", "ns:\n  directory: other\n")
	write(t, "launch.txtar", "echo ok\nstdout '^ok$'\n")
	write(t, "testharness.yaml", "ns:\n  directory: implicit\n")
	write(t, "bad.yaml", "ns:\n  directory: ''\n")
	write(t, "bad-script-config.yaml", "unused: true\n")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"config", "show"}, "ns:\n  directory: implicit\n"},
		{[]string{"-c", "alternate.yaml", "config", "show"}, "ns:\n  directory: other\n"},
		{[]string{"config", "show", "-c", "alternate.yaml"}, "ns:\n  directory: other\n"},
		{[]string{"-c", "absent.yaml", "config", "defaults"}, "ns:\n  directory: /run/netns\n"},
		{[]string{"config", "validate"}, ""},
		{[]string{"-c", "alternate.yaml", "run", "-q", "-C", t.TempDir(), "launch.txtar"}, ""},
	} {
		stdout, stderr, err := inProcess(t, tt.args...)
		got := stdout.String()
		if tt.want != "" {
			got, _, _ = strings.Cut(got, "grpc:\n")
		}
		if err != nil || stderr.Len() != 0 || got != tt.want {
			t.Errorf("%v: stdout=%q stderr=%q error=%v; want %q", tt.args, stdout, stderr, err, tt.want)
		}
	}
	for _, tt := range []struct {
		path string
		want string
	}{
		{"", "nonempty path"},
		{"absent.yaml", "absent.yaml"},
		{"bad.yaml", "ns.directory"},
		{"bad-script-config.yaml", "field unused"},
	} {
		stdout, _, err := inProcess(t, "-c", tt.path, "config", "validate")
		requireConfigError(t, stdout, err, tt.want)
	}
	if err := os.Remove("testharness.yaml"); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := inProcess(t, "config", "show")
	if err != nil || !strings.Contains(stdout.String(), "/run/netns") {
		t.Fatalf("absent implicit config: stdout=%q error=%v", stdout, err)
	}
}

func TestConfigRejectsInvalidYAML(t *testing.T) {
	for _, tt := range []struct{ data, want string }{
		{"ns: [broken", "did not find"},
		{"ns:\n  unknown: true\n", "field unknown"},
		{"ns: {}\nns: {}\n", "already defined"},
		{"ns: {}\n---\nns: {}\n", "single YAML document"},
		{"ns: null\n", "optional pointer"},
		{"---\n", "got null"},
		{"ns:\n  directory: 5\n", "expected string"},
		{"ns: {<<: {directory: /run/netns}}\n", "merges are not supported"},
	} {
		path := filepath.Join(t.TempDir(), "invalid.yaml")
		write(t, path, tt.data)
		stdout, _, err := inProcess(t, "-c", path, "config", "show")
		requireConfigError(t, stdout, err, tt.want)
	}
}

type customConfig struct {
	testharness.Config `yaml:",inline"`
	Probe              struct {
		Enabled   bool              `yaml:"enabled" default:"true"`
		Limit     int8              `yaml:"limit" default:"5" minimum:"0" maximum:"127" description:"Maximum probes."`
		Prefix    string            `yaml:"prefix" default:"start"`
		List      []string          `yaml:"list" default:"[\"one\"]"`
		Labels    map[string]string `yaml:"labels" default:"{\"one\":\"a\"}"`
		Maybe     *string           `yaml:"maybe" default:"set"`
		Unset     *string           `yaml:"unset"`
		Large     uint64            `yaml:"large" default:"18446744073709551615"`
		MaybeList []*int8           `yaml:"maybe_list" default:"[null,1]"`
	} `yaml:"probe"`
}

func TestCustomConfigRoundTripsAndSchema(t *testing.T) {
	defaults, err := testharness.Defaults[customConfig]()
	if err != nil || defaults.Probe.Limit != 5 || !defaults.Probe.Enabled ||
		defaults.Probe.Maybe == nil || *defaults.Probe.Maybe != "set" || defaults.Probe.Unset != nil ||
		len(defaults.Probe.List) != 1 || defaults.Probe.Labels["one"] != "a" ||
		defaults.Probe.Large != ^uint64(0) || len(defaults.Probe.MaybeList) != 2 || defaults.Probe.MaybeList[0] != nil {
		t.Fatalf("programmatic defaults = %+v, %v", defaults, err)
	}
	var out, diagnostics bytes.Buffer
	app := cli.New(cli.Options[customConfig]{
		Stdout: &out,
		Stderr: &diagnostics,
		Validate: func(cfg *customConfig) error {
			if cfg.Probe.Limit < 0 {
				return errors.New("probe.limit is negative")
			}
			return nil
		},
		Configure: func(*testharness.App, *customConfig) error {
			t.Fatal("configuration commands must not initialize the application")
			return nil
		},
	})
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := app.Run(context.Background(), args); err != nil || diagnostics.Len() != 0 {
			t.Fatalf("%v: stdout=%q stderr=%q error=%v", args, &out, &diagnostics, err)
		}
		return out.String()
	}
	dir := t.TempDir()
	explicit := filepath.Join(dir, "override.yaml")
	bad := filepath.Join(dir, "bad.yaml")
	write(t, bad, "probe:\n  limit: -1\n")
	err = app.Run(t.Context(), []string{"-c", bad, "config", "validate"})
	requireConfigError(t, &out, err, "probe.limit")
	write(t, bad, "probe:\n  limit: 128\n")
	err = app.Run(t.Context(), []string{"-c", bad, "config", "validate"})
	requireConfigError(t, &out, err, "128")
	write(t, explicit, "probe:\n  enabled: false\n  limit: 0\n  prefix: ''\n  list: []\n  labels: {}\n  maybe: null\n")
	shown := run("-c", explicit, "config", "show")
	for _, key := range []string{"enabled: false", "limit: 0", "prefix: \"\"", "list: []", "labels: {}", "maybe: null"} {
		if !strings.Contains(shown, key) {
			t.Errorf("override missing %q:\n%s", key, shown)
		}
	}
	for name, yaml := range map[string]string{
		"shown.yaml": shown, "defaults.yaml": run("-c", explicit, "config", "defaults"),
	} {
		path := filepath.Join(dir, name)
		write(t, path, yaml)
		run("-c", path, "config", "validate")
		if again := run("-c", path, "config", "show"); again != yaml {
			t.Errorf("round trip changed %s:\n%s\n!=\n%s", name, again, yaml)
		}
	}
	type property struct {
		Default     json.RawMessage `json:"default"`
		Type        json.RawMessage `json:"type"`
		Min         *int            `json:"minimum"`
		Max         *int            `json:"maximum"`
		Description string          `json:"description"`
	}
	type section struct {
		Additional bool                `json:"additionalProperties"`
		Properties map[string]property `json:"properties"`
	}
	var schema struct {
		Dialect    string             `json:"$schema"`
		Properties map[string]section `json:"properties"`
	}
	raw := run("-c", "absent.yaml", "config", "schema")
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatal(err)
	}
	probe := schema.Properties["probe"].Properties
	limit := probe["limit"]
	var labels map[string]string
	if err := json.Unmarshal(probe["labels"].Default, &labels); err != nil {
		t.Fatal(err)
	}
	var maybeList bytes.Buffer
	if err := json.Compact(&maybeList, probe["maybe_list"].Default); err != nil {
		t.Fatal(err)
	}
	if schema.Dialect == "" || schema.Properties["probe"].Additional ||
		string(schema.Properties["ns"].Properties["directory"].Default) != `"/run/netns"` ||
		string(probe["enabled"].Default) != "true" || string(probe["list"].Type) != `"array"` ||
		len(labels) != 1 || labels["one"] != "a" || !strings.Contains(string(probe["maybe"].Type), `"null"`) ||
		limit.Min == nil || *limit.Min != 0 || limit.Max == nil || *limit.Max != 127 || limit.Description == "" ||
		string(probe["large"].Default) != "18446744073709551615" ||
		maybeList.String() != "[null,1]" {
		t.Errorf("unexpected schema:\n%s", raw)
	}
}

func TestMalformedConfigDefaults(t *testing.T) {
	t.Run("bad scalar", func(t *testing.T) {
		checkMalformedDefault[struct {
			Value int8 `yaml:"value" default:"oops"`
		}](t)
	})
	t.Run("overflow", func(t *testing.T) {
		checkMalformedDefault[struct {
			Value int8 `yaml:"value" default:"128"`
		}](t)
	})
	t.Run("null in scalar collection", func(t *testing.T) {
		checkMalformedDefault[struct {
			Value []int8 `yaml:"value" default:"[null]"`
		}](t)
	})
	t.Run("wrong collection element under pointer", func(t *testing.T) {
		checkMalformedDefault[struct {
			Value *[]int8 `yaml:"value" default:"[128]"`
		}](t)
	})
}

func checkMalformedDefault[T any](t *testing.T) {
	t.Helper()
	type distribution struct {
		testharness.Config `  yaml:",inline"`
		Probe              T `yaml:"probe"`
	}
	var out bytes.Buffer
	app := cli.New(cli.Options[distribution]{Stdout: &out})
	for _, command := range []string{"defaults", "show", "validate", "schema"} {
		err := app.Run(t.Context(), []string{"config", command})
		if err == nil || !strings.Contains(err.Error(), "Probe.Value: invalid default") || out.Len() != 0 {
			t.Errorf("config %s: stdout=%q error=%v; want a default diagnostic", command, &out, err)
		}
		out.Reset()
	}
}

func TestInlineConfigSectionCannotOverrideFieldDefaults(t *testing.T) {
	type Section struct {
		Value int8 `yaml:"value" default:"3"`
	}
	type distribution struct {
		testharness.Config `yaml:",inline"`
		Section            `yaml:",inline" default:"{\"Value\":4}"`
	}
	app := cli.New(cli.Options[distribution]{})
	err := app.Run(t.Context(), []string{"config", "defaults"})
	if err == nil || !strings.Contains(err.Error(), "defaults on the fields of the inline section") {
		t.Fatalf("config defaults = %v; want inline section default diagnostic", err)
	}
}

func TestAggregateDefaultCannotOverlapFieldDefaults(t *testing.T) {
	type Section struct {
		Value int8 `yaml:"value" default:"3"`
	}
	type distribution struct {
		testharness.Config `          yaml:",inline"`
		Sections           []Section `yaml:"sections" default:"[{\"value\":0}]"`
	}
	app := cli.New(cli.Options[distribution]{})
	for _, command := range []string{"defaults", "schema"} {
		err := app.Run(t.Context(), []string{"config", command})
		if err == nil ||
			!strings.Contains(err.Error(), "Sections[].Value: an enclosing field already declares a default") {
			t.Errorf("config %s = %v; want overlapping default diagnostic", command, err)
		}
	}
}

func TestValidationChecksDefaultsBeforeOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "effective.yaml")
	write(t, path, "probe:\n  limit: 0\n")
	app := cli.New(cli.Options[customConfig]{
		Validate: func(cfg *customConfig) error {
			if cfg.Probe.Limit != 0 {
				return errors.New("limit must be zero")
			}
			return nil
		},
	})
	for _, args := range [][]string{{"-c", path, "config", "validate"}, {"config", "schema"}} {
		if err := app.Run(
			t.Context(),
			args,
		); err == nil ||
			!strings.Contains(err.Error(), "configuration defaults: limit must be zero") {
			t.Errorf("%v: error = %v; want invalid defaults", args, err)
		}
	}
}

func requireConfigError(t *testing.T, stdout *bytes.Buffer, err error, want string) {
	t.Helper()
	var status *cli.StatusError
	if stdout.Len() != 0 || !errors.As(err, &status) || status.Status != cli.StatusUsage ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("stdout=%q error=%v; want usage failure containing %q", stdout, err, want)
	}
}

func shapeProbe[C interface{ StandardConfig() testharness.Config }](t *testing.T) error {
	t.Helper()
	app := cli.New(cli.Options[C]{Stdout: new(bytes.Buffer), Stderr: new(bytes.Buffer)})
	return app.Run(context.Background(), nil)
}

func TestConfigShapeIsEnforcedUpFront(t *testing.T) {
	type untagged struct {
		testharness.Config `       yaml:",inline"`
		Notes              string
	}
	type omitted struct {
		testharness.Config `       yaml:",inline"`
		Value              string `yaml:"value,omitempty"`
	}
	type omittedFlow struct {
		testharness.Config `       yaml:",inline"`
		Value              string `yaml:"value,omitempty,flow"`
	}
	type inlined struct {
		testharness.Config `         yaml:",inline"`
		Items              []string `yaml:"items,inline"`
	}
	type inner struct {
		Leaf string `yaml:"leaf"`
	}
	type hidden struct {
		Leaf string `yaml:"leaf"`
	}
	type untaggedEmbed struct {
		testharness.Config `yaml:",inline"`
		inner
	}
	type hiddenEmbed struct {
		testharness.Config `yaml:",inline"`
		hidden             `yaml:",inline"`
	}
	type namedEmbed struct {
		testharness.Config `yaml:",inline"`
		inner              `yaml:"sub,inline"`
	}
	type duplicateKey struct {
		testharness.Config `yaml:",inline"`
		NS                 struct {
			Directory string `yaml:"directory"`
		} `yaml:"ns"`
	}
	type dashFlow struct {
		testharness.Config `       yaml:",inline"`
		One                string `yaml:"-,flow"`
		Two                string `yaml:"-,flow"`
	}
	type unknownOption struct {
		testharness.Config `       yaml:",inline"`
		Value              string `yaml:"value,bogus"`
	}
	type emptyOption struct {
		testharness.Config `       yaml:",inline"`
		Value              string `yaml:"value,"`
	}
	type recursive struct {
		testharness.Config `           yaml:",inline"`
		Bad                *recursive `yaml:"bad"`
	}
	type cycle struct {
		testharness.Config `        yaml:",inline"`
		Kids               []cycle `yaml:"kids"`
	}
	for _, tt := range []struct {
		name, want string
		call       func() error
	}{
		{"untagged", "needs an explicit yaml name", func() error { return shapeProbe[untagged](t) }},
		{"omitted", "must not use omitempty", func() error { return shapeProbe[omitted](t) }},
		{"omitted in flow position", "must not use omitempty", func() error { return shapeProbe[omittedFlow](t) }},
		{"inlined", "inline requires an embedded struct", func() error { return shapeProbe[inlined](t) }},
		{"untagged embed", `explicit yaml:",inline" tag`, func() error { return shapeProbe[untaggedEmbed](t) }},
		{"hidden embed", "must be exported types", func() error { return shapeProbe[hiddenEmbed](t) }},
		{"named embed", "cannot carry a YAML name", func() error { return shapeProbe[namedEmbed](t) }},
		{"duplicate key", `both decode as "ns"`, func() error { return shapeProbe[duplicateKey](t) }},
		{"dash keys collide", `both decode as "-"`, func() error { return shapeProbe[dashFlow](t) }},
		{"unknown option", `unsupported yaml tag option "bogus"`, func() error { return shapeProbe[unknownOption](t) }},
		{"empty option", `unsupported yaml tag option ""`, func() error { return shapeProbe[emptyOption](t) }},
		{"recursive pointer", "nests too deeply or is recursive", func() error { return shapeProbe[recursive](t) }},
		{"recursive slice", "nests too deeply or is recursive", func() error { return shapeProbe[cycle](t) }},
	} {
		if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v; want %q", tt.name, err, tt.want)
		}
	}
}

func shapeProbePointer[C interface{ StandardConfig() testharness.Config }](t *testing.T) error {
	t.Helper()
	app := cli.New(cli.Options[C]{Stdout: new(bytes.Buffer), Stderr: new(bytes.Buffer)})
	return app.Run(context.Background(), nil)
}

func TestConfigShapeRejectsNonStructTypes(t *testing.T) {
	if err := shapeProbePointer[*testharness.Config](t); err == nil ||
		!strings.Contains(err.Error(), "must be a struct type") {
		t.Errorf("pointer configuration: error = %v", err)
	}
	type constrained interface{ StandardConfig() testharness.Config }
	if err := shapeProbePointer[constrained](t); err == nil ||
		!strings.Contains(err.Error(), "must be a struct type") {
		t.Errorf("interface configuration: error = %v", err)
	}
}

// EmbeddedSection is an exported section for shape and round-trip tests.
type EmbeddedSection struct {
	Secret string  `yaml:"secret" default:"hush"`
	Scale  float32 `yaml:"scale"  default:"1"`
	Ratio  float64 `yaml:"ratio"  default:"0.5"`
	Hook   func()  `yaml:"-"`
}

func TestConfigShapeRejectsHookedTypes(t *testing.T) {
	for _, tt := range []struct {
		name, kind string
	}{
		{"duration", "time.Duration"},
		{"time", "time.Time"},
		{"text hooks", "textValue"},
		{"yaml hooks", "yamlValue"},
		{"map key duration", "map key duration"},
	} {
		if err := shapeProbeHooked(t, tt.kind); err == nil ||
			!strings.Contains(err.Error(), "unsupported decoding hooks") {
			t.Errorf("%s: error = %v; want the hooked type rejected", tt.name, err)
		}
	}
}

func shapeProbeHooked(t *testing.T, kind string) error {
	t.Helper()
	switch kind {
	case "time.Duration":
		type distribution struct {
			testharness.Config `yaml:",inline"`
			After              time.Duration `yaml:"after"`
		}
		return shapeProbe[distribution](t)
	case "time.Time":
		type distribution struct {
			testharness.Config `yaml:",inline"`
			Stamp              time.Time `yaml:"stamp"`
		}
		return shapeProbe[distribution](t)
	case "textValue":
		type distribution struct {
			testharness.Config `          yaml:",inline"`
			Custom             textValue `yaml:"custom"`
		}
		return shapeProbe[distribution](t)
	default:
		type distribution struct {
			testharness.Config `          yaml:",inline"`
			Custom             yamlValue `yaml:"custom"`
		}
		return shapeProbe[distribution](t)
	case "map key duration":
		type distribution struct {
			testharness.Config `                     yaml:",inline"`
			Labels             map[hookedKey]string `yaml:"labels"`
		}
		return shapeProbe[distribution](t)
	}
}

// textValue is a distribution type with text hooks, which the configuration
// contract excludes.
type textValue struct{}

func (textValue) MarshalText() ([]byte, error)  { return []byte("text"), nil }
func (t *textValue) UnmarshalText([]byte) error { return nil }

// yamlValue is a distribution type with YAML hooks, which the configuration
// contract excludes.
type yamlValue struct{}

func (yamlValue) MarshalYAML() (any, error)         { return nil, nil }
func (t *yamlValue) UnmarshalYAML(*yaml.Node) error { return nil }

// hookedKey is a string-keyed map key with text hooks: the configuration
// contract excludes it even where the key kind itself is supported.
type hookedKey string

func (hookedKey) MarshalText() ([]byte, error)  { return []byte("key"), nil }
func (t *hookedKey) UnmarshalText([]byte) error { return nil }

func TestConfigShapeAcceptsContractFields(t *testing.T) {
	type distribution struct {
		testharness.Config `yaml:",inline"`
		EmbeddedSection    `yaml:",inline"`
	}
	var out, diagnostics bytes.Buffer
	app := cli.New(cli.Options[distribution]{
		Stdout: &out, Stderr: &diagnostics,
	})
	defaults := func() string {
		t.Helper()
		out.Reset()
		if err := app.Run(context.Background(), []string{"config", "defaults"}); err != nil {
			t.Fatalf("config defaults: %v (stderr %q)", err, &diagnostics)
		}
		return out.String()
	}
	text := defaults()
	for _, want := range []string{"secret: hush", "scale: 1", "ratio: 0.5"} {
		if !strings.Contains(text, want) {
			t.Errorf("defaults missing %q:\n%s", want, text)
		}
	}
	// The embedded section round-trips and rejects a null.
	dir := t.TempDir()
	path := filepath.Join(dir, "override.yaml")
	write(t, path, text)
	if err := app.Run(context.Background(), []string{"-c", path, "config", "validate"}); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	out.Reset()
	write(t, path, "secret: null\n")
	err := app.Run(context.Background(), []string{"-c", path, "config", "show"})
	requireConfigError(t, &out, err, "optional pointer")
	// A float32 out of range is rejected instead of becoming infinity.
	out.Reset()
	write(t, path, "scale: 1e40\n")
	err = app.Run(context.Background(), []string{"-c", path, "config", "show"})
	requireConfigError(t, &out, err, "expected float32")
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
