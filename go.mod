module git.tatikoma.dev/corpix/testharness

go 1.27.0

require (
	git.tatikoma.dev/corpix/atlas v0.0.0-20261213194143-24a5482e7d7f
	git.tatikoma.dev/corpix/testscript v0.0.0-20261213193451-0b799f2f22ef
	github.com/bufbuild/protocompile v0.14.1
	github.com/creasty/defaults v1.8.0
	github.com/fatih/color v1.19.0
	github.com/jhump/protoreflect/v2 v2.0.1
	github.com/mattn/go-isatty v0.0.24
	github.com/swaggest/jsonschema-go v0.3.79
	github.com/urfave/cli/v3 v3.14.0
	github.com/vishvananda/netlink v1.3.1
	github.com/vishvananda/netns v0.0.5
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/net v0.58.0
	golang.org/x/sys v0.47.0
	golang.org/x/tools v0.48.0
	google.golang.org/grpc v1.83.2
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/itchyny/gojq v0.12.20 // indirect
	github.com/itchyny/timefmt-go v0.1.9 // indirect
	github.com/mattn/go-colorable v0.1.14 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/rs/zerolog v1.33.0 // indirect
	github.com/swaggest/refl v1.4.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260819154853-08b0e4226688 // indirect
)

replace github.com/vishvananda/netlink => git.tatikoma.dev/corpix/netlink v0.0.0-20261209133105-54ada0bdd5c7
