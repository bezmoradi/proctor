# Working on the CLI

These rules also cover `cmd/`. [Packages](../docs/architecture.md#packages) says what each package does and may import.

- A new package needs a component in `.go-arch-lint.yml`, and a new import an allowed edge.
- When `sh scripts/check-arch.sh` fails, change the code. Don't widen `mayDependOn` or `canUse` unless the new edge is the point of the change.
