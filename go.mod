module git.tatikoma.dev/corpix/testharness

go 1.27.0

require (
	git.tatikoma.dev/corpix/testscript v0.0.3-0.20261211115558-0a531f9f5418
	github.com/urfave/cli/v3 v3.14.0
	golang.org/x/tools v0.14.0
)

require git.tatikoma.dev/corpix/atlas v0.0.0-20261209161352-30aed59596a6 // indirect

replace git.tatikoma.dev/corpix/testscript => ../testscript
