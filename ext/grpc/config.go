package grpc

import (
	"encoding/base64"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"google.golang.org/grpc/metadata"
)

// Config contains the defaults and exact endpoint keys available to scripts.
type Config struct {
	Defaults  Options             `yaml:"defaults" default:"{\"timeout\":\"0s\"}"`
	Endpoints map[string]Endpoint `yaml:"endpoints" description:"Options by exact endpoint key."`

	directory string
}

// WithConfigDirectory gives relative paths in this configuration a base directory.
func (c Config) WithConfigDirectory(dir string) Config {
	c.directory = dir
	return c
}

// Endpoint optionally substitutes a target for its key.
type Endpoint struct {
	Target  *string `yaml:"target" minLength:"1" description:"Native gRPC target; the endpoint key is used when omitted."`
	Options `yaml:",inline"`
}

// Options is one layer. Nil fields inherit the corresponding option.
type Options struct {
	Timeout        *string              `yaml:"timeout" description:"RPC deadline as a Go duration; zero adds no deadline."`
	ConnectTimeout *string              `yaml:"connect-timeout" description:"Initial readiness timeout as a Go duration; zero creates a lazy channel."`
	MaxRecv        *int32               `yaml:"max-recv-message-size" minimum:"0" maximum:"2147483647" description:"Maximum response size in bytes; zero restores the native default."`
	MaxSend        *int32               `yaml:"max-send-message-size" minimum:"0" maximum:"2147483647" description:"Maximum request size in bytes; zero restores the native default."`
	Plaintext      *bool                `yaml:"plaintext"`
	Insecure       *bool                `yaml:"insecure"`
	CAcert         *string              `yaml:"cacert"`
	Cert           *string              `yaml:"cert"`
	Key            *string              `yaml:"key"`
	Authority      *string              `yaml:"authority"`
	Headers        *map[string][]string `yaml:"headers" description:"Outgoing metadata values by key. Empty map clears all headers. Empty value list deletes its key."`
	WaitForReady   *bool                `yaml:"wait-for-ready"`
	Reflection     *bool                `yaml:"reflection"`
	Protoset       *string              `yaml:"protoset"`
	Proto          *[]string            `yaml:"proto"`
	ImportPath     *[]string            `yaml:"import-path"`
}

type settings struct {
	timeout, connectTimeout      time.Duration
	maxRecv, maxSend             int32
	plaintext, insecure          bool
	cacert, cert, key, authority string
	headers                      metadata.MD
	waitForReady                 *bool
	reflection                   *bool
	protoset                     string
	proto, importPath            []string
	protoBase                    string
}

func (c Config) Validate() error {
	var defaults settings
	if err := defaults.apply(c.Defaults, "."); err != nil {
		return errors.Wrap(err, "grpc.defaults")
	}
	if err := defaults.validate(); err != nil {
		return errors.Wrap(err, "grpc.defaults")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Endpoints)) {
		endpoint := c.Endpoints[name]
		if !validTarget(name) || endpoint.Target != nil && !validTarget(*endpoint.Target) {
			return errors.Errorf("grpc.endpoints[%q]: endpoint and target must be nonempty and contain no control characters", name)
		}
		effective := defaults
		err := effective.apply(endpoint.Options, ".")
		if err == nil {
			err = effective.validate()
		}
		if err != nil {
			return errors.Wrapf(err, "grpc.endpoints[%q]", name)
		}
	}
	return nil
}

func validTarget(s string) bool {
	return strings.TrimSpace(s) != "" && strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r == 127 }) == -1
}

func assign[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func pathAt(base, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

func duration(s *string, field string, dst *time.Duration) error {
	if s == nil {
		return nil
	}
	n, err := time.ParseDuration(*s)
	if err != nil || n < 0 {
		return errors.Errorf("%s must be a nonnegative Go duration", field)
	}
	*dst = n
	return nil
}

func (s *settings) apply(o Options, base string) error {
	if err := s.applyRPC(o); err != nil {
		return err
	}
	if err := duration(o.ConnectTimeout, "connect-timeout", &s.connectTimeout); err != nil {
		return err
	}
	assign(&s.maxRecv, o.MaxRecv)
	assign(&s.maxSend, o.MaxSend)
	assign(&s.plaintext, o.Plaintext)
	assign(&s.insecure, o.Insecure)
	assign(&s.authority, o.Authority)
	for _, field := range []struct {
		name string
		src  *string
		dst  *string
	}{{"cacert", o.CAcert, &s.cacert}, {"cert", o.Cert, &s.cert}, {"key", o.Key, &s.key}} {
		if field.src != nil {
			if strings.ContainsRune(*field.src, 0) {
				return errors.Errorf("%s contains NUL", field.name)
			}
			*field.dst = pathAt(base, *field.src)
		}
	}
	return s.applyDescriptors(o, base)
}

func (s *settings) applyRPC(o Options) error {
	if err := duration(o.Timeout, "timeout", &s.timeout); err != nil {
		return err
	}
	if o.WaitForReady != nil {
		v := *o.WaitForReady
		s.waitForReady = &v
	}
	if o.Headers == nil {
		return nil
	}
	headers, err := decodeHeaders(*o.Headers)
	if err != nil {
		return err
	}
	prior := s.headers.Copy()
	if len(headers) == 0 || prior == nil {
		prior = make(metadata.MD)
	}
	for key, values := range headers {
		if len(values) == 0 {
			delete(prior, key)
		} else {
			prior[key] = values
		}
	}
	s.headers = prior
	return nil
}

func (s *settings) applyDescriptors(o Options, base string) error {
	protoset := o.Protoset != nil && *o.Protoset != ""
	source := o.Proto != nil && len(*o.Proto) != 0
	reflect := o.Reflection != nil && *o.Reflection
	if reflect && (protoset || source) || protoset && source {
		return errors.New("select one descriptor source")
	}
	if reflect || protoset || source {
		s.reflection = nil
	}
	if reflect || source {
		s.protoset = ""
	}
	if reflect || protoset {
		s.proto, s.importPath = nil, nil
	}
	if o.Reflection != nil {
		v := *o.Reflection
		s.reflection = &v
	}
	if o.Protoset != nil {
		if strings.ContainsRune(*o.Protoset, 0) {
			return errors.New("protoset contains NUL")
		}
		s.protoset = pathAt(base, *o.Protoset)
	}
	if o.Proto != nil {
		s.protoBase = base
		paths, err := pathsAt(base, *o.Proto)
		if err != nil {
			return errors.Wrap(err, "proto")
		}
		s.proto = paths
	}
	if o.ImportPath != nil {
		paths, err := pathsAt(base, *o.ImportPath)
		if err != nil {
			return errors.Wrap(err, "import-path")
		}
		s.importPath = paths
	}
	return nil
}

func pathsAt(base string, paths []string) ([]string, error) {
	out := make([]string, len(paths))
	for i, path := range paths {
		if path == "" || strings.ContainsRune(path, 0) {
			return nil, errors.New("paths must be nonempty and contain no NUL")
		}
		out[i] = pathAt(base, path)
	}
	return out, nil
}

func (s settings) validate() error {
	switch {
	case s.maxRecv < 0 || s.maxSend < 0:
		return errors.New("message sizes must be nonnegative")
	case s.plaintext && (s.insecure || s.cacert != "" || s.cert != "" || s.key != ""):
		return errors.New("plaintext conflicts with TLS options")
	case s.insecure && s.cacert != "":
		return errors.New("insecure conflicts with cacert")
	case (s.cert == "") != (s.key == ""):
		return errors.New("cert and key must be supplied together")
	case s.authority != "" && strings.ContainsAny(s.authority, "\x00\r\n\t "):
		return errors.New("invalid authority")
	case len(s.importPath) != 0 && len(s.proto) == 0:
		return errors.New("import-path requires proto")
	case s.reflection != nil && !*s.reflection && s.protoset == "" && len(s.proto) == 0:
		return errors.New("disabling reflection requires a local descriptor source")
	}
	return nil
}

func headerKey(key string) (string, error) {
	key = strings.ToLower(key)
	if key == "" || strings.HasPrefix(key, "grpc-") || strings.IndexFunc(key, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.", r))
	}) != -1 {
		return "", errors.New("invalid outgoing metadata key")
	}
	return key, nil
}

func decodeHeaders(input map[string][]string) (metadata.MD, error) {
	output := make(metadata.MD, len(input))
	for _, name := range slices.Sorted(maps.Keys(input)) {
		key, err := headerKey(name)
		if err != nil {
			return nil, err
		}
		if _, exists := output[key]; exists {
			return nil, errors.Errorf("duplicate metadata key %q", key)
		}
		output[key] = nil
		for _, value := range input[name] {
			if strings.HasSuffix(key, "-bin") {
				if strings.ContainsAny(value, "\r\n") {
					return nil, errors.Errorf("metadata %q requires base64", key)
				}
				decoded, err := base64.StdEncoding.DecodeString(value)
				if err != nil {
					decoded, err = base64.RawStdEncoding.DecodeString(value)
				}
				if err != nil {
					return nil, errors.Errorf("metadata %q requires base64", key)
				}
				value = string(decoded)
			} else if strings.IndexFunc(value, func(r rune) bool { return r < 32 || r > 126 }) != -1 {
				return nil, errors.Errorf("metadata %q requires printable ASCII", key)
			}
			output[key] = append(output[key], value)
		}
	}
	return output, nil
}
