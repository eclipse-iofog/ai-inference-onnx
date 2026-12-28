# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [v0.2.0-rc.3]

### Changed

- **Telemetry:** The engine turns off the telemetry of ONNX Runtime, which is on by default in the library. Earlier versions connect to `mobile.events.data.microsoft.com` after the start and send usage data to Microsoft. In those versions, set `ORT_DISABLE_TELEMETRY` to `1`. To turn the telemetry on, set it to `0`.
- **Images:** The image builds try a download again when it fails, so one dropped connection does not stop a release.

## [v0.2.0-rc.2]

This version has the changes of v0.2.0-rc.1. No engine image was published for v0.2.0-rc.1.

### Security

- **TensorRT on CUDA 13, arm64:** The `libstdc++` in this image is 12.3.0-1ubuntu1~22.04.5, which fixes CVE-2026-95619 and CVE-2026-102010.

### Fixed

- **Images:** The build of the TensorRT images on CUDA 13 failed, because the package archive no longer has the `libstdc++` version that they named. They now take it from the Ubuntu snapshot archive, which keeps older versions.

## [v0.2.0-rc.1]

### Added

- **Request limits:** `MAX_INFLIGHT_BYTES` (`maxInflightBytes`) limits the request bytes that all callers hold together on REST, gRPC and NATS. The default is four times `MAX_PAYLOAD_BYTES`, 128 MiB. A request that does not fit is 503 with `Retry-After: 1`, or `UNAVAILABLE` on gRPC. Health calls are never refused.
- **Parallel runs:** On the CPU, a model version now runs several batches at the same time: by default the cores the container may use, divided by the threads of one run. The model is in memory once. Each active run needs its own working memory. `MODEL_PARALLEL_RUNS` (`modelParallelRuns`) sets the number, and `1` brings back one batch at a time. Accelerators keep one.
- **Settings per model:** `config.pbtxt` sets the parallel runs with `instance_group.count` and the threads with the parameter `intra_op_thread_count`. The engine ignored both before, so check them in files that come from another server.
- **Time limits:** A request body must arrive within 10 seconds plus 1 second for each 64 KiB, and a REST body may not pause for longer than 10 seconds. A slow REST body is 408. A gRPC caller has 40 seconds plus 1 second for each 64 KiB to read a reply, and then loses its connection. An idle REST or gRPC connection closes after 120 seconds. After a stop signal, open gRPC calls have 5 seconds to finish.
- **Metrics:** Histograms show how the request time, the queue time, the run time, and the batch size are spread, per model version. New gauges are the load time of each model version, the queue capacity, and the reserved request bytes with their limit. The existing series do not change.
- **NATS snapshot:** The snapshot has new fields for the spread of the request time, the load time of each model, the queue capacity, and the reserved request bytes with their limit. Its schema is still 1, and older dashboards keep working.
- **Docs:** A new guide, Make a model faster, shows how to quantize a model to INT8, check its answers, and choose threads and batches.

### Changed

- **Model replacement:** A changed model is loaded while the old one serves, and the engine then switches. Before, calls were refused with 503 during every replacement. When the new files cannot load, the old model keeps serving, the index shows `READY` with the `reason`, and `inference_model_reload_failure` counts it. Both models are in memory until the switch. `MODEL_RELOAD=close-first` (`modelReload`) keeps the old order for small devices.
- **Unavailable models:** A call to a model that is `UNAVAILABLE` is now 503 on REST and NATS and `UNAVAILABLE` on gRPC. It was 400 and `FAILED_PRECONDITION`. A client that told the two states apart by the status must read the error text: `model is loading`, or the load reason. The reason that callers see names a file without its directory. The log has the full path.
- **Start:** The ports open before the models load. Live answers at once, ready is 200 when the first model can serve, and a call to a model that is still loading is 503. Files that change during that load are picked up right after it. A stop signal ends the process within seconds, also while a model is loading or reloading.
- **gRPC:** A call without a valid credential is refused when its headers arrive, so the `auth` log line of that call no longer names the model. One connection may have 100 calls open. A message whose decoded size is more than twice `MAX_PAYLOAD_BYTES` is `INVALID_ARGUMENT`.
- **JSON:** A JSON body is decoded without copying its inputs first. The numbers of a tensor are read directly from the body, which takes about half the time for an image and much less memory. A `parameters` object larger than 64 KiB is 400.
- **Tensor buffers:** A tensor larger than 64 KiB takes a buffer of less than twice its size. Before, each tensor above 1 MiB took 32 MiB, or `MAX_PAYLOAD_BYTES`. Parallel calls with such tensors usually need less memory and less time.
- **REST:** An infer reply has a `Content-Length`. A repository index body larger than 64 KiB is 400.
- **CI:** The tests that load a session now run on amd64 and arm64 with the race detector, against the ONNX Runtime library from the engine image. `make test-runtime` runs them locally. `make bench` measures tensor decoding, encoding, tensor buffers, and one session run, and CI prints the result in the job summary.
- **Images:** The images on UBI 9 move from UBI 9.8 to 9.9, and the `golang:1.27.5-trixie` build image digest is refreshed.
- **Threads:** With `INTRA_OP_THREADS` above 1 or `0`, a waiting thread stays awake for 200 microseconds instead of the longer default of ONNX Runtime. It takes fewer cores from other runs.

### Fixed

- **gRPC replies:** A reply larger than `MAX_PAYLOAD_BYTES` is now sent. Before, the call failed with `RESOURCE_EXHAUSTED` after the model had run.
- **NaN and infinity:** A JSON reply for an output that has a NaN or an infinity is now 400 on REST and NATS, and the text says to ask for binary output. It was 500 with an internal error text.
- **FP16, BF16 and text:** Models with these inputs or outputs now work on REST, gRPC and NATS, as the docs say. Before, such a model was `UNAVAILABLE`, or it was `READY` and every call was 500. The text inputs of one request may have at most 1,048,576 elements together, and an element with a zero byte is 400.
- **Other types:** A model with an input or output that no request can carry, such as a sequence or a map, is `UNAVAILABLE` with a reason that names it. Before, it could be `READY` and every call was 500.
- **Batches:** One request that the model rejects no longer fails the other requests in its batch. When a batch fails, each of its requests runs alone, and only the bad one gets the error. A model whose outputs cannot be split by request now answers too, without the speed of batches.
- **Sample deployments:** The two samples in `test/deployment` use the released 0.1.1 images. With the release candidate they named before, the sample role gave no access to the engine, and both images had no `curl` for the health checks. The health check of the vision sample's dashboard now asks port 8080. The samples no longer set 4 threads for every model.
- **NATS with TLS:** The engine now trusts the CA in `NATS_CA_PATH`, which the platform sets, when `NATS_CA_FILE` and `natsCAFile` are not set. It also uses the CA with a `nats://` URL when the server requires TLS. Before, that connection failed unless the system trusted the CA. A `nats://` server without TLS still works. The sample deployments set `SSL_CERT_FILE`, because version 0.1.1 needs it for such a server.
- **config.pbtxt:** A change to only `max_batch_size` or `max_queue_delay_microseconds` was ignored until the model file changed. It now applies without a load.
- **Reload:** A call that waited for the execution slot while its model was replaced could fail with 500.
- **Memory:** The memory of a replaced or removed model goes back to the system. Before, the process kept much of it and grew with each replacement.
- **Metrics:** The series of a removed model came back when its last run ended after the removal, and stayed until a restart.
- **Tests:** Two NATS listener tests sent a request before the listener had subscribed and could fail on a slow machine.
- **Tests:** Two tests that start the engine at the same time could pick the same port.
- `make vulncheck` and `make security-code` now install the pinned govulncheck (v1.11.0) and gosec (v2.30.0) on every run, so both are always built with the Go in use. A copy left over from an older Go could not load Go 1.27 packages. `make lint` reinstalls golangci-lint when the binary is not v2.16.0.

## [dashboard/v0.2.0-rc.1]

### Added

- **Overview:** A new Overview page lists the engines and models that need attention, with the reason, and shows the request rate, the failures, and the time per request of all engines together. The lists of engines and models have a search and a filter.
- **Request time:** The pages show the time within which 95% of the requests finish.
- **Engine page:** The page of an engine also shows the room in each queue, the reserved request memory, and the load time of each model. An engine of version 0.1.1 still works, without these values and the 95% time.

### Changed

- **Design:** The pages have a new design, also for phones, and take new values without a reload. The Nodes page is gone, and `/nodes` leads to `/engines`. An engine that stops sending is shown as **No data** for 1 hour. Before, it disappeared after 30 seconds. Models are listed per version. The fonts are part of the image, and a content policy lets the pages load only their own files.
- **Images:** The image moves from UBI 9.8 to 9.9, and the `golang:1.27.5-trixie` build image digest is refreshed.

### Fixed

- **NATS with TLS:** The dashboard now trusts the CA in `NATS_CA_PATH`, which the platform sets, when `NATS_CA_FILE` is not set. It also uses the CA with a `nats://` URL when the server requires TLS. Before, that connection failed unless the system trusted the CA. A `nats://` server without TLS still works.

## [v0.1.1]

### Security

- **Toolchain:** The engine is built with Go 1.27.5, which fixes GO-2026-7037, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052 in the standard library.
- **Dependencies:** `golang.org/x/net` is v0.64.0, which fixes GO-2026-7051 and GO-2026-7052. `github.com/klauspost/compress` is v1.20.2, which fixes GO-2026-6865. `golang.org/x/crypto`, `golang.org/x/sys` and `golang.org/x/text` move to v0.60.0, v0.50.0 and v0.44.0 because `golang.org/x/net` v0.64.0 requires them.

### Changed

- **Images:** The `golang:1.27.5-trixie` build image and the distroless `cc-debian13:nonroot` digests are refreshed.
- **Quality gate:** golangci-lint is v2.16.0, govulncheck is v1.11.0 and gosec is v2.30.0. The earlier pins cannot load Go 1.27 code.
- **SBOM tooling:** `licensegen` is now a thin program on the shared license-gen v1.0.0 library (`github.com/Datasance/license-gen`). It keeps its own collectors for the runtime images and the `-release` mode. `SBOM.md` and `LICENSE-3RD-PARTY.md` are unchanged. In `sbom.cdx.json` and `sbom.spdx.json` only the tool name and version and the document IDs change.

## [dashboard/v0.1.1]

### Added

- **Theme choice:** The side navigation has **Light**, **Dark** and **Auto** theme links. `GET /theme?set=light|dark|auto&next=<path>` stores the choice in a `theme` cookie and returns to the page, so the choice stays across the 10-second refresh. **Auto** removes the cookie and follows the browser setting. The redirect only goes to a path on the dashboard. The pages still load no scripts.

### Security

- **Toolchain:** The dashboard is built with Go 1.27.5, which fixes GO-2026-7051 and GO-2026-7052 in the standard library.
- **Dependencies:** `github.com/klauspost/compress` is v1.20.2, which fixes GO-2026-6865. `golang.org/x/crypto` and `golang.org/x/sys` move to v0.60.0 and v0.50.0 to match the engine.

### Changed

- **Images:** The `golang:1.27.5-trixie` build image digest is refreshed.
- **Pages:** The pages use a light theme, or a dark navy theme when the browser or operating system prefers dark and no theme is chosen, with a side navigation, cards, tables and status badges. Loading is blue and stale is amber. Text uses the Geist font when the browser has it and the system font otherwise. Charts use five series colors as solid lines, then the same colors as dashed lines, and the eleventh and later models share grey. The pages still load no scripts, fonts or images.

## [v0.1.0]

### Changed

- Edgelet auth checks one API group. `apiGroupPrefix` (`API_GROUP_PREFIX`) selects `{prefix}.inference.iofog.org/v2`. When it is unset and both `EDGELET_APPLICATION_NAME` and `EDGELET_MICROSERVICE_NAME` are set, the group is `{application}.{microservice}.inference.iofog.org/v2`. Otherwise the group is `inference.iofog.org/v2`. A prefix that is not DNS labels exits the process. In `edgelet` mode, both names set and either name not a DNS label also exits when the prefix is unset. `start` logs the group as `api_group`.
- The toolchain and the engine images use Go 1.26.11. The UBI 9.8 and distroless base digests are refreshed.

## [dashboard/v0.1.0]

### Changed

- The dashboard image is built with Go 1.26.11. The UBI 9.8 minimal and micro digests are refreshed.

## [v0.1.0-rc.5]

### Added

- A UBI engine image includes `curl`, `grep`, and zone data at `/usr/share/zoneinfo`. `curl` is the live health check, and the libraries it loads are in the image. A `TZ` value selects the local time for logs. The default is UTC. The riscv64 image does not include them.


## [dashboard/v0.1.0-rc.5]

### Added

- The dashboard image includes `curl`, `grep`, and zone data at `/usr/share/zoneinfo`. `curl` is the health check, and the libraries it loads are in the image. A `TZ` value selects the local time for logs. The default is UTC.

## [v0.1.0-rc.4]

### Added

- Server metadata extensions include the execution provider chain and the ONNX Runtime version, on REST, gRPC, and NATS. A CPU image reports `execution_providers:CPUExecutionProvider` and `ort_version:1.31.0`. The metrics snapshot carries the same facts as `execution_providers` and `ort_version`. An empty chain and an empty version mean the runtime library did not load.

### Changed

- Server metadata `name` is the server id. `version` is the engine version linked into the image, or `dev` when the binary was built without one.
- The engine writes one JSON event per line. After settings load, every line includes `service` and `server_id`. Infer on HTTP, gRPC, and NATS shares one record: transport, model, version, request id, status, and duration. The log also records startup settings, an unavailable model and its reason, each denied REST or gRPC call, and a metrics publish that failed. A successful infer stays at debug. Tokens, credentials, and tensor values stay out of the log.

## [dashboard/v0.1.0-rc.4]

### Changed

- Nodes, Models, and the engine summary use the last 15 minutes. A quiet latest snapshot no longer clears the rate, the error percentage, or the latency.
- The request-rate graph uses green for success and red for failure. Model lines use a separate palette and are labeled `name:version`.
- Queue depth is one cell in the graph grid. Model cards sit side by side, at most four on a row. The model name is the card title, and the version is a badge under it.
- Live, Ready, and NATS connected are badges. Success and each failure reason on a model card are badges.
- The engine view shows the ONNX Runtime version and the execution provider chain from the snapshot, each as a badge. An empty version or an empty chain is unknown.

## [dashboard/v0.1.0-rc.3]

### Added

- The engine view graphs request rate, request latency, queue latency, compute latency, and queue depth for the last 15 minutes. Each page reloads every 10 seconds.

### Changed

- Latency is the time added since the previous snapshot, divided by the successes added since that snapshot. Nodes and Models show the request rate, the error percentage, and that latency. A model link on the engine view limits the graphs to that model.

## [v0.1.0-rc.3]

### Added

- Software bill of materials. The repository root carries `SBOM.md`, `LICENSE-3RD-PARTY.md`, `sbom.cdx.json`, and `sbom.spdx.json` for the source tree. The engine image SBOM is the registry attestation on the pushed image. A release attaches a CycloneDX file and an SPDX file for each CPU runtime archive.

### Fixed

- `sbom.cdx.json` and `sbom.spdx.json` list required and optional components that have a version. Excluded modules stay in `SBOM.md` and `LICENSE-3RD-PARTY.md`. Generating those documents no longer appends unused module checksums to `go.sum`.
- UBI 9 builds no longer install the `curl` package. The base image already provides `curl-minimal`, and the two packages conflict. This covers the QNN, OpenVINO, and TensorRT engine and runtime images.
- A TensorRT archive extracts its top-level headers and libraries. The CUDA-style `targets` paths are not in that archive.
- The MIGraphX runtime image installs `migraphx` and `migraphx-devel` from the ROCm 7.1 image and compiles with GCC 13. The engine image installs the same packages when it stages the ROCm libraries.

## [v0.1.0-rc.2] - 2026-10-21

### Fixed

- A model directory that is a symlink is loaded. A directory whose name starts with `..` is not a model.

### Changed

- A UBI engine image includes a shell, so an exec session can start. The riscv64 image does not.

## [dashboard/v0.1.0-rc.2] - 2026-10-21

### Changed

- The dashboard image includes a shell, so an exec session can start.

## [v0.1.0-rc.1] - 2026-10-21

### Added

- Initial release. REST, gRPC, and NATS serve one model repository with the Open Inference Protocol.
- Dynamic batching groups requests for a model. A request can carry a binary tensor.
- Execution-provider images cover CPU, CUDA, TensorRT, QNN, OpenVINO, and MIGraphX. CPU is the catalog default.
- Metrics record success, failure, queue depth, batch size, and duration. Prometheus and NATS publish the same numbers.
- The dashboard reads those metrics. It does not run inference.
- Operator docs describe the repository, configuration, calls, metrics, images, and day-to-day tasks.

## [dashboard/v0.1.0-rc.1] - 2026-10-21

### Added

- The dashboard shows three views: Nodes, Models, and Engine.
- The dashboard image does not link ONNX Runtime and does not run inference.
