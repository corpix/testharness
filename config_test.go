package testharness_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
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
		if err != nil || stderr.Len() != 0 || stdout.String() != tt.want {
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
		Enabled bool              `yaml:"enabled" default:"true"`
		Limit   int               `yaml:"limit" default:"5" minimum:"0" description:"Maximum probes."`
		Prefix  string            `yaml:"prefix" default:"start"`
		List    []string          `yaml:"list" default:"[\"one\"]"`
		Labels  map[string]string `yaml:"labels" default:"{\"one\":\"a\"}"`
		Maybe   *string           `yaml:"maybe" default:"set"`
		Unset   *string           `yaml:"unset"`
	} `yaml:"probe"`
}

func TestCustomConfigRoundTripsAndSchema(t *testing.T) {
	var out, diagnostics bytes.Buffer
	app := testharness.NewCLI(testharness.CLIOptions[customConfig]{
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
	err := app.Run(t.Context(), []string{"-c", bad, "config", "validate"})
	requireConfigError(t, &out, err, "probe.limit")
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
	if schema.Dialect == "" || schema.Properties["probe"].Additional ||
		string(schema.Properties["ns"].Properties["directory"].Default) != `"/run/netns"` ||
		string(probe["enabled"].Default) != "true" || string(probe["list"].Type) != `"array"` ||
		len(labels) != 1 || labels["one"] != "a" || !strings.Contains(string(probe["maybe"].Type), `"null"`) ||
		limit.Min == nil || *limit.Min != 0 || limit.Description == "" {
		t.Errorf("unexpected schema:\n%s", raw)
	}
}

func requireConfigError(t *testing.T, stdout *bytes.Buffer, err error, want string) {
	t.Helper()
	var status *testharness.StatusError
	if stdout.Len() != 0 || !errors.As(err, &status) || status.Status != testharness.StatusUsage ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("stdout=%q error=%v; want usage failure containing %q", stdout, err, want)
	}
}

func shapeProbe[C interface{ StandardConfig() testharness.Config }](t *testing.T) error {
	t.Helper()
	app := testharness.NewCLI(testharness.CLIOptions[C]{Stdout: new(bytes.Buffer), Stderr: new(bytes.Buffer)})
	return app.Run(context.Background(), nil)
}

func TestConfigShapeIsEnforcedUpFront(t *testing.T) {
	type untagged struct {
		testharness.Config `yaml:",inline"`
		Notes              string
	}
	type omitted struct {
		testharness.Config `yaml:",inline"`
		Value              string `yaml:"value,omitempty"`
	}
	type inlined struct {
		testharness.Config `yaml:",inline"`
		Items              []string `yaml:"items,inline"`
	}
	for _, tt := range []struct {
		name, want string
		call       func() error
	}{
		{"untagged", "needs an explicit yaml name", func() error { return shapeProbe[untagged](t) }},
		{"omitted", "must not use omitempty", func() error { return shapeProbe[omitted](t) }},
		{"inlined", "inline requires a struct", func() error { return shapeProbe[inlined](t) }},
	} {
		if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v; want %q", tt.name, err, tt.want)
		}
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
