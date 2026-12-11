package testharness

import (
	"bytes"
	"io"
	"math"
	"os"
	"reflect"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext/ns"
	"github.com/creasty/defaults"
	"github.com/swaggest/jsonschema-go"
	"go.yaml.in/yaml/v3"
)

// Config contains the standard distribution's settings. Custom distributions
// embed it with yaml:",inline" alongside their own typed sections.
type Config struct {
	NS ns.Config `yaml:"ns"`
}

func (c Config) StandardConfig() Config { return c }

// Defaults allocates a fresh configuration and applies its default tags.
// Callers can override it before passing it to New.
func Defaults[C any]() (C, error) {
	var cfg C
	if reflect.ValueOf(&cfg).Elem().Kind() != reflect.Struct {
		return cfg, errors.New("configuration must be a struct")
	}
	err := defaults.Set(&cfg)
	return cfg, err
}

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
	if err := prepareYAML(document.Content[0], reflect.ValueOf(cfg).Elem()); err != nil {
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
				!math.IsInf(n, 0) && !math.IsNaN(n)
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
		if !field.IsExported() {
			continue
		}
		tag, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if field.Tag.Get("yaml") == ",inline" && field.Type.Kind() == reflect.Struct {
			if nested := yamlField(value.Field(i), name); nested.IsValid() {
				return nested
			}
		} else if tag != "-" && tag == name {
			return value.Field(i)
		}
	}
	return reflect.Value{}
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
