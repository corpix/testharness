// Configuration file mechanics for the CLI: discovery, strict decoding with
// presence handling, shape enforcement, and JSON Schema generation. The
// configuration types and declarative defaults live in the testharness
// package; the CLI owns everything file- and format-shaped.

package cli

import (
	"bytes"
	"encoding"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"github.com/swaggest/jsonschema-go"
	"go.yaml.in/yaml/v3"
)

func loadConfig[C any](path string, explicit bool, cfg *C) error {
	if !explicit {
		path = "testharness.yaml"
	} else if path == "" {
		return errors.New("--config requires a nonempty path")
	}
	data, err := os.ReadFile(path)
	if !explicit && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := decodeConfig(data, cfg); err != nil {
		return errors.Errorf("%s: %w", path, err)
	}
	return nil
}

func decodeConfig(data []byte, cfg any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		if err == io.EOF {
			return nil
		}
		return err
	}
	if err := decoder.Decode(new(yaml.Node)); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("expected a single YAML document")
	}
	root := document.Content[0]
	if root.ShortTag() == "!!null" {
		return errors.Errorf("line %d: expected a YAML mapping, got null", root.Line)
	}
	if err := prepareYAML(root, reflect.ValueOf(cfg).Elem()); err != nil {
		return err
	}
	decoder = yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	return decoder.Decode(cfg)
}

// prepareYAML checks the supported YAML forms and clears populated map fields
// that are present in the input. yaml.v3 otherwise merges into existing maps.
func prepareYAML(node *yaml.Node, value reflect.Value) error {
	if node.Kind == yaml.AliasNode {
		return errors.Errorf("line %d: YAML aliases are not supported", node.Line)
	}
	if node.ShortTag() == "!!null" {
		if value.IsValid() && value.Kind() != reflect.Pointer {
			return errors.Errorf("line %d: null requires an optional pointer field", node.Line)
		}
		return nil
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			value = reflect.New(value.Type().Elem()).Elem()
		} else {
			value = value.Elem()
		}
	}
	switch node.Kind {
	case yaml.MappingNode:
		if value.Kind() == reflect.Map {
			value.SetZero()
		}
		for i := 0; i < len(node.Content); i += 2 {
			key, item := node.Content[i], node.Content[i+1]
			if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
				return errors.Errorf("line %d: expected a string key (YAML merges are not supported)", key.Line)
			}
			var field reflect.Value
			switch value.Kind() {
			case reflect.Struct:
				field = yamlField(value, key.Value)
			case reflect.Map:
				field = reflect.New(value.Type().Elem()).Elem()
			}
			if err := prepareYAML(item, field); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			var element reflect.Value
			if value.Kind() == reflect.Slice {
				element = reflect.New(value.Type().Elem()).Elem()
			}
			if err := prepareYAML(item, element); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		tag := node.ShortTag()
		var valid bool
		switch value.Kind() {
		case reflect.Invalid:
			return nil // the strict decoder diagnoses unknown fields
		case reflect.String:
			valid = tag == "!!str"
		case reflect.Bool:
			valid = tag == "!!bool"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			valid = tag == "!!int"
		case reflect.Float32, reflect.Float64:
			var n float64
			valid = (tag == "!!int" || tag == "!!float") && node.Decode(&n) == nil &&
				!math.IsInf(n, 0) && !math.IsNaN(n) && !value.OverflowFloat(n)
		}
		if !valid {
			return errors.Errorf("line %d: expected %s, got %s", node.Line, value.Kind(), tag)
		}
	}
	return nil
}

func yamlField(value reflect.Value, name string) reflect.Value {
	for i := range value.NumField() {
		field := value.Type().Field(i)
		key, opts := yamlTagOptions(field)
		// Only the bare "-" excludes a field; match the validator's rules.
		if key == "-" && len(opts) == 0 {
			continue
		}
		// yaml/v3 skips unexported non-anonymous fields, inlines embedded
		// structs carrying the explicit inline option, and can still set the
		// exported fields of unexported embedded types through reflection.
		if !field.Anonymous && !field.IsExported() {
			continue
		}
		if field.Anonymous && hasOption(opts, "inline") {
			if nested := yamlField(value.Field(i), name); nested.IsValid() {
				return nested
			}
			continue
		}
		if key == name {
			return value.Field(i)
		}
	}
	return reflect.Value{}
}

// unsupportedDecoding reports whether t carries marshal or unmarshal hooks,
// or is one of the standard types whose text forms the configuration loader
// does not support: hooks bypass the strict decoder and the adapter, and
// their round trips do not agree with the generated schema.
func unsupportedDecoding(t reflect.Type) bool {
	if t == reflect.TypeFor[time.Duration]() || t == reflect.TypeFor[time.Time]() {
		return true
	}
	for _, iface := range []reflect.Type{
		reflect.TypeFor[yaml.Unmarshaler](),
		reflect.TypeFor[yaml.Marshaler](),
		reflect.TypeFor[encoding.TextUnmarshaler](),
		reflect.TypeFor[encoding.TextMarshaler](),
	} {
		if t.Implements(iface) || reflect.PointerTo(t).Implements(iface) {
			return true
		}
	}
	return false
}

// yamlTagOptions splits a yaml tag into its name and options, so that
// options in any position are honored and multi-option tags cannot bypass a
// check. A trailing comma yields an empty option, which validation rejects.
func yamlTagOptions(field reflect.StructField) (name string, opts []string) {
	name, rest, hasOpts := strings.Cut(field.Tag.Get("yaml"), ",")
	if hasOpts {
		opts = strings.Split(rest, ",")
	}
	return name, opts
}

func hasOption(opts []string, want string) bool {
	for _, opt := range opts {
		if opt == want {
			return true
		}
	}
	return false
}

// validateConfigShape enforces the documented configuration contract on a
// distribution's type before any file is decoded. The contract: every
// non-excluded field has an explicit yaml name, embedded structs carry the
// explicit inline option, omitempty is rejected because a zero override has
// to survive a show/reload round trip, and only supported kinds appear. The
// walk also flattens the YAML keys of every struct level, so duplicate keys
// across inline embeds are rejected here instead of panicking inside the
// YAML decoder.
func validateConfigShape(t reflect.Type, path string, depth int) error {
	if _, err := configKeys(t, map[string]string{}, path, depth); err != nil {
		return err
	}
	return nil
}

// configKeys walks one configuration type, collecting the YAML keys its
// struct level decodes. Nested structs, slices, and maps get their own key
// namespaces; inline embeds share the enclosing struct's.
func configKeys(t reflect.Type, keys map[string]string, path string, depth int) (map[string]string, error) {
	// The bound holds at the top of every step, so a cycle through slices,
	// maps, or struct fields terminates, not only one through pointers.
	if depth > 16 {
		return nil, errors.Errorf("configuration type %s nests too deeply or is recursive", path)
	}
	for t.Kind() == reflect.Pointer {
		// Each indirection spends budget, so a recursive pointer type such
		// as `type P *P` terminates instead of looping forever.
		depth++
		if depth > 16 {
			return nil, errors.Errorf("configuration type %s nests too deeply or is recursive", path)
		}
		t = t.Elem()
	}
	if unsupportedDecoding(t) {
		return nil, errors.Errorf("configuration field %s uses a type with unsupported decoding hooks", path)
	}
	switch t.Kind() {
	case reflect.Struct:
		for i := range t.NumField() {
			field := t.Field(i)
			name, opts := yamlTagOptions(field)
			at := field.Name
			if path != "" {
				at = path + "." + at
			}
			if hasOption(opts, "omitempty") {
				return nil, errors.Errorf("configuration field %s must not use omitempty: zero values have to round-trip", at)
			}
			for _, opt := range opts {
				if opt != "flow" && opt != "inline" {
					// An unknown option makes the YAML decoder panic while
					// building the struct info; reject it with a diagnosis.
					return nil, errors.Errorf("configuration field %s has unsupported yaml tag option %q", at, opt)
				}
			}
			// Only the bare "-" excludes a field: "-,flow" is a field keyed
			// "-", exactly as the decoder sees it.
			if name == "-" && len(opts) == 0 {
				continue
			}
			if !field.Anonymous && !field.IsExported() {
				continue
			}
			if field.Anonymous {
				if name != "" {
					return nil, errors.Errorf("configuration field %s: embedded structs are inlined and cannot carry a YAML name", at)
				}
				if !hasOption(opts, "inline") {
					// Without the explicit option the decoder keys the embed
					// by its type name while the schema flattens it.
					return nil, errors.Errorf("configuration field %s: embedded structs need an explicit yaml:\",inline\" tag", at)
				}
				if field.Type.Kind() != reflect.Struct {
					return nil, errors.Errorf("configuration field %s: inline requires an embedded struct", at)
				}
				if !field.IsExported() {
					// An unexported embed decodes but its declarative defaults
					// and schema section would not apply: the three must agree.
					return nil, errors.Errorf("configuration field %s: embedded sections must be exported types", at)
				}
				if _, err := configKeys(field.Type, keys, path, depth+1); err != nil {
					return nil, err
				}
				continue
			}
			if hasOption(opts, "inline") {
				return nil, errors.Errorf("configuration field %s: inline requires an embedded struct", at)
			}
			if name == "" {
				return nil, errors.Errorf("configuration field %s needs an explicit yaml name", at)
			}
			if prev, dup := keys[name]; dup {
				return nil, errors.Errorf("configuration fields %s and %s both decode as %q", prev, at, name)
			}
			keys[name] = at
			if _, err := configKeys(field.Type, map[string]string{}, at, depth+1); err != nil {
				return nil, err
			}
		}
	case reflect.Slice:
		if _, err := configKeys(t.Elem(), map[string]string{}, path+"[]", depth+1); err != nil {
			return nil, err
		}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return nil, errors.Errorf("configuration map %s needs string keys", path)
		}
		if unsupportedDecoding(t.Key()) {
			return nil, errors.Errorf("configuration map %s uses a key type with unsupported decoding hooks", path)
		}
		if _, err := configKeys(t.Elem(), map[string]string{}, path+"{}", depth+1); err != nil {
			return nil, err
		}
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
	default:
		return nil, errors.Errorf("configuration field %s has unsupported kind %s", path, t.Kind())
	}
	return keys, nil
}

func configSchema(cfg any) (jsonschema.Schema, error) {
	var reflector jsonschema.Reflector
	schema, err := reflector.Reflect(cfg, jsonschema.PropertyNameTag("yaml"),
		jsonschema.InterceptSchema(func(p jsonschema.InterceptSchemaParams) (bool, error) {
			if p.Processed && p.Schema.HasType(jsonschema.Object) && p.Schema.AdditionalProperties == nil {
				closed := false
				p.Schema.AdditionalProperties = &jsonschema.SchemaOrBool{TypeBoolean: &closed}
			}
			return false, nil
		}),
		jsonschema.InterceptNullability(func(p jsonschema.InterceptNullabilityParams) {
			if p.Type.Kind() == reflect.Pointer {
				p.Schema.AddType(jsonschema.Null)
			} else {
				p.Schema.RemoveType(jsonschema.Null)
			}
		}),
		func(ctx *jsonschema.ReflectContext) {
			ctx.InlineRefs = true
		},
	)
	schema.WithSchema("http://json-schema.org/draft-07/schema#")
	return schema, err
}
