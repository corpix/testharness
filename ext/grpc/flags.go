package grpc

import (
	"os"
	"strconv"
	"strings"

	"google.golang.org/grpc/codes"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

type flagSet uint8

const (
	connectFlags flagSet = iota
	callFlags
	streamFlags
	sendFlags
	finishFlags
)

type flags struct {
	Options
	data, file   *string
	expect       codes.Code
	show         bool
	clearHeaders bool
}

func parseFlags(args []string, mode flagSet) (flags, error) {
	var result flags
	seen := make(map[string]bool)
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		name, value, hasValue := strings.Cut(arg, "=")
		if !mode.accepts(name) {
			return result, testscript.Usage(errors.Errorf("unexpected option %q", name))
		}
		multi := name == "--header" || name == "--clear-header" || name == "--proto" || name == "--import-path"
		if !multi && seen[name] {
			return result, testscript.Usage(errors.Errorf("duplicate %s", name))
		}
		seen[name] = true
		switch name {
		case "--plaintext", "--insecure", "--reflection", "--wait-for-ready", "--show-status", "--clear-headers":
			if !hasValue {
				value = "true"
			}
		default:
			if !hasValue {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") {
					return result, testscript.Usage(errors.Errorf("%s requires a value", name))
				}
				value, args = args[0], args[1:]
			}
		}
		if err := result.set(name, value); err != nil {
			return result, testscript.Usage(err)
		}
	}
	if result.data != nil && result.file != nil {
		return result, testscript.Usage(errors.New("--data and --file are mutually exclusive"))
	}
	if result.file != nil && *result.file == "" {
		return result, testscript.Usage(errors.New("--file requires a nonempty path"))
	}
	if result.ImportPath != nil && len(*result.ImportPath) == 1 && (*result.ImportPath)[0] == "" {
		*result.ImportPath = []string{}
	}
	return result, nil
}

func (mode flagSet) accepts(name string) bool {
	switch name {
	case "--timeout", "--wait-for-ready", "--header", "--clear-header", "--clear-headers":
		return mode == connectFlags || mode == callFlags || mode == streamFlags
	case "--connect-timeout", "--max-recv-message-size", "--max-send-message-size", "--plaintext", "--insecure",
		"--cacert", "--cert", "--key", "--authority", "--reflection", "--protoset", "--proto", "--import-path":
		return mode == connectFlags
	case "--data", "--file":
		return mode == callFlags || mode == sendFlags
	case "--expect-code", "--show-status":
		return mode == callFlags || mode == finishFlags
	default:
		return false
	}
}

func (f *flags) set(name, value string) error {
	switch name {
	case "--timeout":
		f.Timeout = &value
	case "--connect-timeout":
		f.ConnectTimeout = &value
	case "--max-recv-message-size", "--max-send-message-size":
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n < 0 {
			return errors.Errorf("%s requires a nonnegative 32-bit integer", name)
		}
		size := int32(n)
		if name == "--max-recv-message-size" {
			f.MaxRecv = &size
		} else {
			f.MaxSend = &size
		}
	case "--plaintext", "--insecure", "--reflection", "--wait-for-ready", "--show-status", "--clear-headers":
		if value != "true" && value != "false" {
			return errors.Errorf("%s requires true or false", name)
		}
		enabled := value == "true"
		switch name {
		case "--plaintext":
			f.Plaintext = &enabled
		case "--insecure":
			f.Insecure = &enabled
		case "--reflection":
			f.Reflection = &enabled
		case "--wait-for-ready":
			f.WaitForReady = &enabled
		case "--show-status":
			f.show = enabled
		case "--clear-headers":
			f.clearHeaders = enabled
		}
	case "--cacert":
		f.CAcert = &value
	case "--cert":
		f.Cert = &value
	case "--key":
		f.Key = &value
	case "--authority":
		f.Authority = &value
	case "--protoset":
		f.Protoset = &value
	case "--proto":
		appendPath(&f.Proto, value)
	case "--import-path":
		appendPath(&f.ImportPath, value)
	case "--data":
		f.data = &value
	case "--file":
		f.file = &value
	case "--header", "--clear-header":
		key, content, found := strings.Cut(value, ":")
		if found != (name == "--header") {
			return errors.Errorf("invalid %s argument", name)
		}
		key, err := headerKey(key)
		if err != nil {
			return err
		}
		if f.Headers == nil {
			headers := make(map[string][]string)
			f.Headers = &headers
		}
		if name == "--header" {
			(*f.Headers)[key] = append((*f.Headers)[key], content)
		} else if _, present := (*f.Headers)[key]; !present {
			(*f.Headers)[key] = nil
		}
	case "--expect-code":
		for code := codes.OK; code <= codes.Unauthenticated; code++ {
			if code.String() == value {
				f.expect = code
				return nil
			}
		}
		return errors.New("invalid gRPC status name")
	}
	return nil
}

func appendPath(paths **[]string, value string) {
	if *paths == nil {
		values := []string{value}
		*paths = &values
	} else {
		**paths = append(**paths, value)
	}
}

func (f flags) payload(inv *testscript.Invocation) ([]byte, error) {
	if f.data != nil {
		return []byte(*f.data), nil
	}
	if f.file == nil {
		return nil, nil
	}
	data, err := os.ReadFile(inv.State.Path(*f.file))
	if err != nil {
		return nil, testscript.OperationFailed(errors.Wrap(err, "read request"))
	}
	if data == nil {
		data = []byte{}
	}
	return data, nil
}
