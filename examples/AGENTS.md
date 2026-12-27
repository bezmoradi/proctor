# Working on the examples

- `sample/` is a Go module of its own, outside `go.work`, so a `go` command at the root doesn't reach it; `scripts/check-go.sh` and `scripts/lint.sh go` do.
- `sample/proctor/` uses only official drivers.
- `driver-python/proctor/proctor.yaml` pins its `python` image by digest. Move it to what the tag names now with `proctor drivers pin -c examples/driver-python/proctor/proctor.yaml`, outside CI ([Pinning](../docs/guides/repository-drivers.md#pinning)).
