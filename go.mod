module git.tatikoma.dev/corpix/testharness

go 1.27.0

require (
	git.tatikoma.dev/corpix/atlas v0.0.0-20261209161352-30aed59596a6
	git.tatikoma.dev/corpix/testscript v0.0.0-20261211175323-be7cedd5f5c92
	github.com/creasty/defaults v1.8.0
	github.com/fatih/color v1.19.0
	github.com/mattn/go-isatty v0.0.20
	github.com/swaggest/jsonschema-go v0.3.79
	github.com/urfave/cli/v3 v3.14.0
	github.com/vishvananda/netns v0.0.5
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/tools v0.14.0
)

require (
	github.com/mattn/go-colorable v0.1.14 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/rs/zerolog v1.33.0 // indirect
	github.com/swaggest/refl v1.4.0 // indirect
	github.com/vishvananda/netlink v1.3.1 // indirect
	golang.org/x/net v0.57.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260819154853-08b0e4226688 // indirect
	google.golang.org/grpc v1.79.3 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/vishvananda/netlink => git.tatikoma.dev/corpix/netlink v0.0.0-20261209133105-54ada0bdd5c7
