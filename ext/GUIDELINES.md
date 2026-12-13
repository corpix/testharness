# Testharness Extension Design Guidelines

All extensions must provide a consistent scripting experience and follow the same execution, composition, and lifecycle contracts.

- **Command API.** Prefer established command-line conventions. Use consistent terminology, argument ordering, option naming, and reference syntax. Equivalent concepts must have equivalent interfaces across extensions.

- **Execution.** Use the engine's existing foreground and background execution primitives. Declare supported modes explicitly. Share implementation logic between execution modes wherever possible.

- **Composition.** Support named and scoped resources where applicable. Both forms must expose equivalent capabilities and reuse the same underlying implementation. Use existing scope bindings and command delegation.

- **Resource ownership.** Every acquired resource must have an explicit owner and lifetime. Context cancellation is the authoritative lifetime termination signal. Use existing cleanup primitives and ensure cleanup completes according to the engine's lifecycle guarantees.

- **Cancellation.** Propagate execution contexts and deadlines throughout all blocking operations. Cancellation must interrupt the underlying work, not merely stop waiting for it.

- **State isolation.** Access mutable interpreter state only during synchronous command execution. Background tasks must own the required snapshots of arguments, paths, environment, and input data.

- **Input and output.** Consume and produce data through established engine mechanisms. Return primary results through stdout and diagnostics through stderr. Preserve capture semantics. Never write directly to process output streams.

- **Errors and assertions.** Preserve the engine's distinction between usage errors, operation failures, assertion failures, cancellation, and infrastructure failures. Never implement command expectation handling independently.

- **Configuration.** Introduce configuration only when justified by reusable environment-specific settings. Use typed configuration, explicit defaults, deterministic merging, and validation. Explicit command options override inherited values, including false, zero, and empty values.

- **Paths.** Resolve script-supplied paths relative to the script's current working directory. Resolve configuration-supplied paths relative to the configuration file.

- **Extensibility.** Prefer established libraries and their semantics over custom implementations. Expose a minimal, idiomatic Go API consistent with the extension registry.

- **Architectural boundaries.** Do not duplicate engine capabilities, introduce extension-specific lifecycle mechanisms, or bypass established contracts. Missing shared capabilities should be addressed through minimal, general-purpose improvements.

- **Verification.** Test observable command behavior using txtar fixtures. Use Go tests for concurrency, cancellation, ownership, and failure paths. Document supported behavior and limitations explicitly.

Consistency takes precedence over extension-local convenience. New conventions must be justified as reusable testharness conventions rather than isolated exceptions.
