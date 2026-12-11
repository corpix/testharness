module git.tatikoma.dev/corpix/testharness

go 1.27.0

require (
	git.tatikoma.dev/corpix/atlas v0.0.0-20261209161352-30aed59596a6
	git.tatikoma.dev/corpix/testscript v0.0.3-0.20261211115558-0a531f9f5418
	github.com/urfave/cli/v3 v3.14.0
	github.com/vishvananda/netns v0.0.5
	golang.org/x/tools v0.14.0
)

require (
	github.com/mattn/go-colorable v0.1.13 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/rs/zerolog v1.33.0 // indirect
	github.com/vishvananda/netlink v1.3.1 // indirect
	golang.org/x/net v0.57.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260819154853-08b0e4226688 // indirect
	google.golang.org/grpc v1.79.3 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace (
	git.tatikoma.dev/corpix/testscript => ../testscript
	github.com/vishvananda/netlink => git.tatikoma.dev/corpix/netlink v0.0.0-20261209133105-54ada0bdd5c7
)
