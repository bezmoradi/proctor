# Working on the protocol module

`proctor` and the official drivers share this module; every other driver implements the [Driver protocol](../docs/reference/driver-protocol.md) by itself, so that page must say all it needs.

A change to a message (a field or method added, removed or renamed, or a value read differently) also, in the same change:

- bumps `protocol.Version`, so a driver built on another module is refused when it starts (INT-24) instead of failing its calls;
- updates [Driver protocol](../docs/reference/driver-protocol.md);
- updates the Python example driver in `examples/driver-python/`, which CI runs.

`hello`'s `protocol` field and the refusal message `versionRefusal` in `protocol.go` never change ([Versions](../docs/reference/driver-protocol.md#versions)).
