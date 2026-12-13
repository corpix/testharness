package grpc

import (
	"encoding/base64"
	"maps"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc/metadata"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/internal/config"
	"git.tatikoma.dev/corpix/testharness/internal/path"
	"git.tatikoma.dev/corpix/testharness/internal/ptr"
)

// Config contains the defaults and exact endpoint keys available to scripts.
type Config struct {
	Defaults  Options             `yaml:"defaults"  default:"{\"timeout\":\"0s\"}"`
	Endpoints map[string]Endpoint `yaml:"endpoints"                                description:"Options by exact endpoint key."`
}

// Endpoint optionally substitutes a target for its key.
type Endpoint struct {
	Target  *string `yaml:"target"  minLength:"1" description:"Native gRPC target; the endpoint key is used when omitted."`
	Options `        yaml:",inline"`
}

// Options is one layer. Nil fields inherit the corresponding option.
type Options struct {
	Timeout        *string              `yaml:"timeout"               description:"RPC deadline as a Go duration; zero adds no deadline."`
	ConnectTimeout *string              `yaml:"connect-timeout"       description:"Initial readiness timeout as a Go duration; zero creates a lazy channel."`
	MaxRecv        *int32               `yaml:"max-recv-message-size" description:"Maximum response size in bytes; zero restores the native default."                                minimum:"0" maximum:"2147483647"`
	MaxSend        *int32               `yaml:"max-send-message-size" description:"Maximum request size in bytes; zero restores the native default."                                 minimum:"0" maximum:"2147483647"`
	Plaintext      *bool                `yaml:"plaintext"`
	Insecure       *bool                `yaml:"insecure"`
	CAcert         *string              `yaml:"cacert"`
	Cert           *string              `yaml:"cert"`
	Key            *string              `yaml:"key"`
	Authority      *string              `yaml:"authority"`
	Headers        *map[string][]string `yaml:"headers"               description:"Outgoing metadata values by key. Empty map clears all headers. Empty value list deletes its key."`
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
	var (
		defaults settings
		err      error
	)
	err = defaults.apply(c.Defaults, ".")
	if err != nil {
		return errors.Wrap(err, "grpc.defaults")
	}
	err = defaults.validate()
	if err != nil {
		return errors.Wrap(err, "grpc.defaults")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Endpoints)) {
		endpoint := c.Endpoints[name]
		if !config.IsNonEmptyASCII(name) || endpoint.Target != nil && !config.IsNonEmptyASCII(*endpoint.Target) {
			return errors.Errorf(
				"grpc.endpoints[%q]: endpoint and target must be nonempty and contain no control characters",
				name,
			)
		}
		effective := defaults
		err = effective.apply(endpoint.Options, ".")
		if err == nil {
			err = effective.validate()
		}
		if err != nil {
			return errors.Wrapf(err, "grpc.endpoints[%q]", name)
		}
	}
	return nil
}

func (s *settings) apply(o Options, base string) error {
	err := s.applyRPC(o)
	if err != nil {
		return err
	}
	err = s.applyRPCAuth(o, base)
	if err != nil {
		return err
	}
	return s.applyDescriptors(o, base)
}

func (s *settings) applyRPC(o Options) error {
	err := config.Duration(o.Timeout, "timeout", &s.timeout)
	if err != nil {
		return err
	}
	s.waitForReady = ptr.Clone(o.WaitForReady)
	if o.Headers != nil {
		headers, err := s.decodeHeaders(*o.Headers)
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
	}

	err = config.Duration(o.ConnectTimeout, "connect-timeout", &s.connectTimeout)
	if err != nil {
		return err
	}
	ptr.Assign(&s.maxRecv, o.MaxRecv)
	ptr.Assign(&s.maxSend, o.MaxSend)

	return nil
}

func (s *settings) applyRPCAuth(o Options, base string) error {
	var err error
	ptr.Assign(&s.plaintext, o.Plaintext)
	ptr.Assign(&s.insecure, o.Insecure)
	ptr.Assign(&s.authority, o.Authority)
	for _, field := range []struct {
		name string
		src  *string
		dst  *string
	}{
		{"cacert", o.CAcert, &s.cacert},
		{"cert", o.Cert, &s.cert},
		{"key", o.Key, &s.key},
	} {
		if field.src != nil {
			*field.dst, err = path.At(base, *field.src)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *settings) applyDescriptors(o Options, base string) error {
	var (
		protoset = o.Protoset != nil && *o.Protoset != ""
		source   = o.Proto != nil && len(*o.Proto) != 0
		reflect  = o.Reflection != nil && *o.Reflection
		err      error
	)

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
	s.reflection = ptr.Clone(o.Reflection)

	if o.Protoset != nil {
		s.protoset, err = path.At(base, *o.Protoset)
		if err != nil {
			return errors.Wrap(err, "protoset")
		}
	}
	if o.Proto != nil {
		s.protoBase = base
		paths, err := path.At(base, *o.Proto)
		if err != nil {
			return errors.Wrap(err, "proto")
		}
		s.proto = paths
	}
	if o.ImportPath != nil {
		paths, err := path.At(base, *o.ImportPath)
		if err != nil {
			return errors.Wrap(err, "import-path")
		}
		s.importPath = paths
	}
	return nil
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

func (s *settings) decodeHeaders(input map[string][]string) (metadata.MD, error) {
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
