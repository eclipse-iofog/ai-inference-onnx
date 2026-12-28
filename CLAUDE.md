# ai-inference-onnx

This repository is the ONNX inference engine (`github.com/eclipse-iofog/ai-inference-onnx`). One process loads ONNX models from a model repository and serves them with the Open Inference Protocol. The dashboard is a second Go module in the same repository.

## Module layout

```
cmd/inference/                 engine main
internal/config
internal/auth
internal/discover
internal/session
internal/batch
internal/httpapi
internal/grpcapi
internal/natsapi
internal/metrics
internal/ort                   thin wrapper over the official Go bindings
internal/testmodel             small ONNX models that tests build
api/openinference/v2/          protocol buffers, generated during the build
testdata/models/               one small ONNX file, committed
dashboard/                     second module, its own command and internal packages
build/                         engine and dashboard Dockerfiles
build/onnxruntime/             runtime Dockerfiles and the recorded runtime digests
scripts/                       pinned ONNX Runtime build, digest checker, image test, quality-linux, vulncheck
docs/                          operator docs, published
Makefile                       local and CI quality gate
```

## Tests

`make test` covers both modules without loading a session. The engine module runs `CGO_ENABLED=0 go test -count=1 ./...`, then `CGO_ENABLED=1 go test -race -count=1` on the packages with no cgo files. The dashboard module runs `CGO_ENABLED=1 go test -race -count=1 ./...`.

`make quality` runs lint, vet, security-code, vulncheck, and `make test`.

`ORT_LIB_PATH` is required when a test loads a session. Set it to the shared library file. `make test` does not load a session and does not need that variable. `make test-runtime` runs the packages that load a session, with the race detector. `make bench` measures tensor decoding, encoding, and one session run. Both need the variable.

## Dashboard

The dashboard module does not link ONNX Runtime. The pages are templates in `dashboard/internal/page/templates`, and their style, script and fonts are in `dashboard/internal/page/assets`. The content policy refuses inline style and script and any other server, so keep both in files there.

A directory under `assets/brand` holds the mark, the icon and the product name of one brand. The build argument `BRAND` of `build/Dockerfile.dashboard` selects it. Code does not name a brand. A build without `BRAND` shows no mark.

## Comments

Comments stay in product terms.
