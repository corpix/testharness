package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/wellknownimports"
	"github.com/jhump/protoreflect/v2/protoprint"
	"github.com/jhump/protoreflect/v2/protoresolve"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"

	// Reflection can omit dependencies that are standard protobuf imports.
	_ "google.golang.org/protobuf/types/known/anypb"
	_ "google.golang.org/protobuf/types/known/apipb"
	_ "google.golang.org/protobuf/types/known/durationpb"
	_ "google.golang.org/protobuf/types/known/emptypb"
	_ "google.golang.org/protobuf/types/known/fieldmaskpb"
	_ "google.golang.org/protobuf/types/known/sourcecontextpb"
	_ "google.golang.org/protobuf/types/known/structpb"
	_ "google.golang.org/protobuf/types/known/timestamppb"
	_ "google.golang.org/protobuf/types/known/typepb"
	_ "google.golang.org/protobuf/types/known/wrapperspb"
	_ "google.golang.org/protobuf/types/pluginpb"
)

type descriptors struct {
	files    protoresolve.Resolver
	types    protoresolve.TypeResolver
	services func() ([]protoreflect.FullName, error)
	close    func()
	reset    func()
}

func loadDescriptors(ctx context.Context, options settings) (*descriptors, error) {
	if options.protoset == "" && len(options.proto) == 0 {
		return nil, nil
	}
	var roots []string
	var source protocompile.Resolver
	var err error
	if options.protoset != "" {
		roots, source, err = descriptorSet(options.protoset)
	} else {
		roots, source, err = protoSources(options)
	}
	if err != nil {
		return nil, err
	}
	compiler := protocompile.Compiler{Resolver: wellknownimports.WithStandardImports(source), SourceInfoMode: protocompile.SourceInfoStandard}
	compiled, err := compiler.Compile(ctx, roots...)
	if err != nil {
		return nil, err
	}
	var files protoregistry.Files
	seen := make(map[string]bool)
	for _, file := range compiled {
		if err := registerFile(&files, seen, file); err != nil {
			return nil, err
		}
	}
	local := protoresolve.ResolverFromPool(&files)
	all := protoresolve.Combine(local, protoresolve.ResolverFromPool(protoregistry.GlobalFiles))
	return &descriptors{files: local, types: all.AsTypeResolver(), close: func() {}, reset: func() {}, services: func() ([]protoreflect.FullName, error) {
		var services []protoreflect.FullName
		files.RangeFiles(func(file protoreflect.FileDescriptor) bool {
			for i := 0; i < file.Services().Len(); i++ {
				services = append(services, file.Services().Get(i).FullName())
			}
			return true
		})
		return services, nil
	}}, nil
}

func registerFile(files *protoregistry.Files, seen map[string]bool, file protoreflect.FileDescriptor) error {
	if seen[file.Path()] {
		return nil
	}
	seen[file.Path()] = true
	for i := 0; i < file.Imports().Len(); i++ {
		if err := registerFile(files, seen, file.Imports().Get(i).FileDescriptor); err != nil {
			return err
		}
	}
	return files.RegisterFile(file)
}

func descriptorSet(path string) ([]string, protocompile.Resolver, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &set); err != nil {
		return nil, nil, err
	}
	files := make(map[string]*descriptorpb.FileDescriptorProto, len(set.File))
	var roots []string
	for _, file := range set.File {
		name := file.GetName()
		if name == "" || files[name] != nil {
			return nil, nil, errors.Errorf("duplicate or empty descriptor file name %q", name)
		}
		roots = append(roots, name)
		files[name] = file
	}
	if len(roots) == 0 {
		return nil, nil, errors.New("empty descriptor set")
	}
	return roots, protocompile.ResolverFunc(func(name string) (protocompile.SearchResult, error) {
		if file := files[name]; file != nil {
			return protocompile.SearchResult{Proto: file}, nil
		}
		return protocompile.SearchResult{}, os.ErrNotExist
	}), nil
}

func protoSources(options settings) ([]string, protocompile.Resolver, error) {
	search := slices.Clone(options.importPath)
	paths := make(map[string]string, len(options.proto))
	var names []string
	for _, path := range options.proto {
		name := ""
		for _, root := range options.importPath {
			if rel, ok := relativeTo(root, path); ok {
				name = rel
				break
			}
		}
		if name == "" {
			root := options.protoBase
			if rel, ok := relativeTo(root, path); ok {
				name = rel
			} else {
				root, name = filepath.Dir(path), filepath.Base(path)
			}
			if !slices.Contains(search, root) {
				search = append(search, root)
			}
		}
		name = filepath.ToSlash(name)
		if prior, exists := paths[name]; exists {
			if prior != path {
				return nil, nil, errors.Errorf("multiple proto files have import name %q", name)
			}
			continue
		}
		names = append(names, name)
		paths[name] = path
	}
	resolver := &protocompile.SourceResolver{ImportPaths: search}
	return names, protocompile.ResolverFunc(func(name string) (protocompile.SearchResult, error) {
		if path, ok := paths[name]; ok {
			file, err := os.Open(path)
			return protocompile.SearchResult{Source: file}, err
		}
		return resolver.FindFileByPath(name)
	}), nil
}

func relativeTo(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	return rel, err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func methodName(raw string) (protoreflect.FullName, protoreflect.Name, error) {
	service, method, ok := strings.Cut(strings.TrimPrefix(raw, "/"), "/")
	if !ok || !protoreflect.FullName(service).IsValid() || !protoreflect.Name(method).IsValid() {
		return "", "", testscript.Usage(errors.New("method must be Service/Method"))
	}
	return protoreflect.FullName(service), protoreflect.Name(method), nil
}

func (d *descriptors) service(name protoreflect.FullName) (protoreflect.ServiceDescriptor, error) {
	desc, err := d.files.FindDescriptorByName(name)
	if err != nil {
		return nil, err
	}
	service, ok := desc.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, errors.Errorf("%s is not a service", name)
	}
	return service, nil
}

func (d *descriptors) method(raw string) (protoreflect.MethodDescriptor, error) {
	serviceName, name, err := methodName(raw)
	if err != nil {
		return nil, err
	}
	service, err := d.service(serviceName)
	if err != nil {
		return nil, err
	}
	method := service.Methods().ByName(name)
	if method == nil {
		return nil, errors.Errorf("method %s/%s not found", serviceName, name)
	}
	return method, nil
}

func (d *descriptors) request(ctx context.Context, method protoreflect.MethodDescriptor, data []byte) (*dynamicpb.Message, error) {
	msg := dynamicpb.NewMessage(method.Input())
	unmarshal := protojson.UnmarshalOptions{Resolver: d.types}
	if data != nil {
		if err := unmarshal.Unmarshal(data, msg); err != nil {
			return nil, operationError(ctx, "decode request JSON", err)
		}
	}
	if err := proto.CheckInitialized(msg); err != nil {
		return nil, operationError(ctx, "initialize request", err)
	}
	return msg, nil
}

func (d *descriptors) response(msg proto.Message) (string, error) {
	marshal := protojson.MarshalOptions{Resolver: d.types}
	data, err := marshal.Marshal(msg)
	if err != nil {
		return "", err
	}
	// protojson may vary binary whitespace. Compact gives scripts stable
	// spacing without changing protobuf's JSON encoding rules.
	var output bytes.Buffer
	if err := json.Compact(&output, data); err != nil {
		return "", err
	}
	output.WriteByte('\n')
	return output.String(), nil
}

func introspect(bound *connection, describe bool) testscript.Handler {
	return func(inv *testscript.Invocation) (testscript.Task, error) {
		conn, args, err := resource(inv, bound)
		if err != nil {
			return nil, err
		}
		if len(args) > 1 || describe && len(args) != 1 {
			return nil, testscript.ErrUsage
		}
		var name protoreflect.FullName
		if len(args) == 1 {
			name = protoreflect.FullName(args[0])
			if describe && strings.Contains(args[0], "/") {
				service, method, err := methodName(args[0])
				if err != nil {
					return nil, err
				}
				name = service.Append(method)
			}
			if !name.IsValid() {
				return nil, testscript.Usage(errors.New("invalid protobuf symbol"))
			}
		}
		return func(parent context.Context) (string, string, error) {
			ctx, end := conn.rpcContext(parent, conn.options)
			defer end()
			d := conn.descriptors(ctx, conn.options)
			defer d.close()
			var text string
			var err error
			switch {
			case describe:
				var desc protoreflect.Descriptor
				desc, err = d.files.FindDescriptorByName(name)
				if err == nil {
					printer := protoprint.Printer{}
					text, err = printer.PrintProtoToString(desc)
					if text != "" && !strings.HasSuffix(text, "\n") {
						text += "\n"
					}
				}
			case name == "":
				var services []protoreflect.FullName
				services, err = d.services()
				slices.Sort(services)
				var output strings.Builder
				for _, service := range services {
					output.WriteString(string(service) + "\n")
				}
				text = output.String()
			default:
				var service protoreflect.ServiceDescriptor
				service, err = d.service(name)
				if err == nil {
					methods := make([]string, service.Methods().Len())
					for i := range methods {
						methods[i] = string(name) + "/" + string(service.Methods().Get(i).Name())
					}
					slices.Sort(methods)
					if len(methods) != 0 {
						text = strings.Join(methods, "\n") + "\n"
					}
				}
			}
			return text, "", operationError(ctx, "descriptor introspection", err)
		}, nil
	}
}
