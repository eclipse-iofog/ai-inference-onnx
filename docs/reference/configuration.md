---
title: Engine configuration reference
description: Every engine setting as a YAML key and an environment variable, with defaults, the listen ports, TLS, the NATS CA and logging.
audience: operator
---

# Engine configuration reference

The engine reads `/etc/inference/config.yaml`. `CONFIG_PATH` selects another path. A missing file is normal. Environment variables are a complete configuration. The environment overrides the file, and the file overrides the built-in default.

A missing `AUTH_MODE` exits the process. A log level other than `debug`, `info`, `warn`, or `error` exits the process. The comparison ignores case.

Listeners bind all interfaces. REST listens on 8000, gRPC on 8001, and metrics on 8002. The dashboard listens on 8080.

| YAML key | Environment variable | Default |
|---|---|---|
| `modelsPath` | `MODELS_PATH` | `/models` |
| `knowledgePath` | `KNOWLEDGE_PATH` | `/knowledge` |
| `httpPort` | `HTTP_PORT` | `8000` |
| `grpcPort` | `GRPC_PORT` | `8001` |
| `metricsPort` | `METRICS_PORT` | `8002` |
| `authMode` | `AUTH_MODE` | required |
| `authStaticToken` | `AUTH_STATIC_TOKEN` | required when `authMode` is `static` |
| `apiGroupPrefix` | `API_GROUP_PREFIX` | unset. See [API group](#api-group) |
| `natsServerUrl` | `NATS_SERVER_URL` | unset, and NATS stays off |
| `natsCredsPath` | `NATS_CREDS_PATH` | unset, and NATS stays off |
| `natsCAFile` | `NATS_CA_FILE` | unset, and then `NATS_CA_PATH`, which the platform sets. An empty value counts as unset |
| `tlsEnabled` | `TLS_ENABLED` | `false` |
| `tlsCert` | `TLS_CERT` | unset. Required when TLS is enabled |
| `tlsKey` | `TLS_KEY` | unset. Required when TLS is enabled |
| `tlsCA` | `TLS_CA` | unset. Set only when clients must present a certificate |
| `logLevel` | `LOG_LEVEL` | `info`. An empty value counts as unset |
| `intraOpThreads` | `INTRA_OP_THREADS` | `1` |
| `modelParallelRuns` | `MODEL_PARALLEL_RUNS` | `0`, automatic. See [Scheduling](scheduling.md#parallel-runs) |
| `interOpThreads` | `INTER_OP_THREADS` | `1` |
| `maxPayloadBytes` | `MAX_PAYLOAD_BYTES` | 32 MiB |
| `maxInflightBytes` | `MAX_INFLIGHT_BYTES` | 4 × `maxPayloadBytes`, 128 MiB |
| `queueCapacity` | `QUEUE_CAPACITY` | `8` |
| `modelReload` | `MODEL_RELOAD` | `load-first`. `close-first` keeps only one copy of a model in memory. See [Read a reload](../user-guide/reload.md) |
| `batchDelayMicroseconds` | `BATCH_DELAY_US` | `0` |
| `metricsInterval` | `METRICS_INTERVAL` | `10s` |
| `serverId` | `ENGINE_SERVER_ID` | see below |

NATS stays off unless both `natsServerUrl` and `natsCredsPath` are set. When a model file omits its own batch delay, `batchDelayMicroseconds` is the delay. `metricsInterval` is a duration, and the default publishes a snapshot every 10 seconds.

## Request limits

`maxPayloadBytes` limits one request: the tensors, the names, and the JSON header or the gRPC message around them. It does not limit replies. `maxInflightBytes` limits the request bytes that all callers hold together on REST, gRPC, and NATS. A value below 1 exits the process. A request that does not fit is refused with 503 on REST and NATS and `UNAVAILABLE` on gRPC, `server is busy with other requests`. REST adds `Retry-After: 1`. A single request that is larger than `maxInflightBytes` runs when no other request holds bytes.

| Request | What counts |
|---|---|
| Binary tensors | The body, from before it is read until the reply is written |
| JSON | The body while it arrives. Twice the JSON text and the size of the decoded tensors from then on |
| gRPC | `maxPayloadBytes` until the message has arrived, because its size is not known before. Then the decoded message, and a second copy of typed `contents` |
| NATS upload | The header and the declared suffix, from the accept to the result |

Health calls never count and are never refused. Metadata and index calls count on gRPC only, while their message arrives. A gRPC call waits up to 1 second for room.

The limit covers request bytes. What finished requests leave behind comes on top until the server frees it, which it does early when the limit is nearly reached. Models, model outputs, and the memory of ONNX Runtime come on top.

| Time limit | Value |
|---|---|
| Request headers on REST, the handshake on gRPC | 10 seconds |
| A pause inside a REST body | 10 seconds |
| A whole body on REST, gRPC, and NATS | 10 seconds, plus 1 second for each 64 KiB |
| The next slice of a NATS upload | 5 seconds |
| Reading a reply on REST | 10 seconds, plus 1 second for each 64 KiB |
| Reading a reply on gRPC | 40 seconds, plus 1 second for each 64 KiB |
| One blocked write to a gRPC connection | 60 seconds |
| An idle REST or gRPC connection | 120 seconds |
| Open gRPC calls after a stop signal | 5 seconds, then they are closed |

On gRPC the time limits count the bytes that the connection carries in that direction. A gRPC caller that does not read a reply in time loses its connection, with every call on it, because gRPC cannot take back one reply. The bytes of other replies on that connection count too, up to 100 times the size of the reply. A JSON `parameters` object is at most 64 KiB. A gRPC message whose decoded size is more than twice `maxPayloadBytes` is `INVALID_ARGUMENT`.

One gRPC connection may have 100 calls open. A client library waits when it reaches that number.

## API group

`apiGroupPrefix` is unset by default. An empty value counts as unset. The environment overrides the file. The value is the scope in front of `inference.iofog.org/v2`. How the process chooses the group, and when an unusable value exits, is in [Authentication](auth.md). `start` records the chosen group as `api_group`.

## TLS

`tlsEnabled` defaults to false, so REST is plain HTTP and gRPC is h2c. When `tlsEnabled` is true, REST and gRPC present `tlsCert` and `tlsKey`. Both paths are required, and both files must be readable at startup. A missing file, or only one of the pair, exits the process. `tlsCA`, when set, must be readable, and both listeners then require a client certificate that chains to that CA. When `tlsCA` is unset, clients do not present a certificate. When `tlsEnabled` is false, the three paths are not read.

`TLS_ENABLED` accepts `true` and `false`, ignoring case. Any other value exits the process. The metrics port stays plain HTTP when TLS is enabled. A TLS terminator in front of the container remains valid while `tlsEnabled` is false.

## NATS CA

`natsCAFile` is the CA that the engine and the dashboard trust when the NATS connection uses TLS. The dashboard reads only the variables. The first of these that is not empty applies:

1. `NATS_CA_FILE`
2. `natsCAFile` in the config file
3. `NATS_CA_PATH`. The platform sets it when `natsAccess` is `true`, also where the server does not use TLS

Without all three, the system trust store applies. A CA file replaces the system trust store for this connection.

The URL decides whether TLS is required. With `tls://`, the client accepts only TLS. With `nats://`, it uses TLS when the server requires it, and connects without TLS otherwise. It then does not read the CA file. When one URL in a list is `tls://`, all of them require TLS. A missing CA file on a TLS connection retries and does not exit. This file is the CA for the NATS client. It is separate from the certificate REST and gRPC present.

## Telemetry

The engine sends no usage data. ONNX Runtime has its own telemetry, which sends data about the system, the models and the runs to Microsoft, and is on by default in the library. The engine turns it off by setting `ORT_DISABLE_TELEMETRY` to `1` before the library starts. Set `ORT_DISABLE_TELEMETRY` to `0` to turn it on. An empty value counts as unset. To keep it off, leave the variable unset, or use `1`, `true`, `yes`, `on` or `y`. Any other value turns it on. The [ONNX Runtime privacy page](https://github.com/microsoft/onnxruntime/blob/v1.31.0/docs/Privacy.md) describes the telemetry.

Versions up to v0.2.0-rc.2 do not set it. Set `ORT_DISABLE_TELEMETRY` to `1` there.

## Logging

One JSON logger writes to stdout. `logLevel` is `debug`, `info`, `warn`, or `error`. After settings load, every line includes `service` (`inference`) and `server_id`.

The message is the event name. The detail is in attributes. A failure is an `error` attribute.

| Level | What it records |
|---|---|
| `info` | `start` with the safe settings. `listener` for HTTP, gRPC, and metrics. `runtime` with the ONNX Runtime version and the execution providers. `model` when a model is `READY` or a load starts. NATS connected, disconnected, or closed. `stopping` on a signal, and `stopped` when shutdown finishes. |
| `warn` | A NATS retry. `model` when a model is `UNAVAILABLE`, including the load `reason`, or when new files could not load and the old model still serves. `auth` for each denied REST or gRPC call. `infer` when a caller is rejected. `listener` when a gRPC caller does not read a reply in time and its connection is closed. `cache` when the user cache directory cannot be read. `metrics` when a snapshot cannot be published. |
| `error` | A step the process attempted and could not finish. The message is `configuration`, `authentication`, `listen`, `runtime`, `models`, `watch`, `serve`, `stop`, `nats`, or `infer` when a run did not finish. |
| `debug` | `infer` for a call that finished, and `batch` for a run. Timing is `duration_us` on infer, and `queue_wait_us` and `run_us` on a batch. |

`start` records the engine version, the auth mode, the API group, the three ports, and whether TLS is on. It also records the model and knowledge paths, the reload order, the queue capacity, the payload limit, the limit on all request bytes, the thread counts, the batch delay, the metrics interval, and whether NATS is enabled. It does not record the static token, a NATS URL, a credentials path, or a certificate path. NATS stays off when that field is false, and the process does not dial.

`infer` is one record for HTTP, gRPC, and NATS. It names `transport`, the model, the version, the caller request id, the HTTP status, and `duration_us`. gRPC also names `grpc_code`. A failure adds `error` and `error_kind`. An id longer than 256 bytes is cut. Success stays at debug.

`auth` names the transport, the HTTP method and path or the gRPC method, the model when the call names one and its message was read, and `decision` (`unauthenticated` or `forbidden`). Health and metrics stay open and are not logged. Each denied call is one line.

A failed metrics publish is one `warn`. Further failures stay quiet until a publish succeeds or one metrics interval has passed.

The log never contains the static token, a bearer token, a JWT, the creds file, a private key, or tensor values. The NATS CA file and the TLS files are paths in the configuration. Their contents are not logged.

## Server id

`serverId` is one token. It must not contain `.`, `*`, or `>`. An empty value counts as unset. A value that contains one of those characters exits the process.

Resolution order:

1. `EDGELET_MICROSERVICE_UID`, when the platform set it.
2. `ENGINE_SERVER_ID`, or the YAML key `serverId`, when the platform variable is absent. The environment overrides the file.
3. A new id for that process, when neither is set.

Server metadata reports this id as `name` on REST, gRPC, and NATS. `version` is the engine version linked into the image. A binary built without that version reports `dev`.

## Dashboard

The dashboard process has its own `LOG_LEVEL`, `TLS_ENABLED`, `TLS_CERT`, `TLS_KEY`, and `TLS_CA`, with the same defaults: `info`, TLS off, and the three paths unset. It listens on 8080, and `PORT` selects another port. It does not read the engine config file. TLS off on the engine does not change the dashboard.

## Model file

An optional `config.pbtxt` in the model directory may set `default_model_filename`, `max_batch_size`, `version_policy`, `dynamic_batching.max_queue_delay_microseconds`, `instance_group.count`, and the parameter `intra_op_thread_count`, as described in [the model file guide](../user-guide/config-pbtxt.md). How those batch settings apply to the one queue per version is in [Scheduling](scheduling.md). The container user, `supplementalGroups`, and the `/var/cache/inference` volume are in [Images](images.md). They are not keys in this file.
