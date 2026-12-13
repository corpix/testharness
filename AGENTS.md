# Repository Guidelines

Read and follow [GUIDELINES.md](GUIDELINES.md) completely before working in
this repository.

**testharness** is a standalone infrastructure-testing toolkit: a wrapper
around the `git.tatikoma.dev/corpix/testscript` scripting engine that
layers higher-level helpers on top of it — the application and
configuration API, the packaged CLI, and the standard extensions (gRPC,
jq, namespaces). It is not a test harness for testscript and owns none of
the engine's behavior: the scripting language and its built-in commands
live in that dependency, and changes there belong to that repository. A
sibling checkout of testscript under the same parent directory is that
upstream engine, not part of this repository. The fixtures here exercise
this toolkit's own commands, not the engine's.
