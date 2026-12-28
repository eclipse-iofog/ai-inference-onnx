---
title: Metrics reference
description: The Prometheus metric names on the metrics port and the snapshot the engine publishes on NATS for the dashboard.
audience: operator
---

# Metrics reference

`GET /metrics` listens on port 8002. The path is open in every authentication mode. The listener stays plain HTTP when [TLS](configuration.md) is enabled on REST and gRPC. A scrape does not increment a counter. Any other path on this port is 404.

The published prefix is `inference_`. It is not `nv_inference_`.

Prometheus labels are `model`, `version`, and `reason`. The histograms also have `le`. `reason` is only on `inference_request_failure`. `inference_model_reload_failure` has only `model`. The server id is not a label. A scrape distinguishes targets with `instance`.

## Names

One success is one request that returned a result. A batch counts as one request. `inference_count` adds the batch size. `inference_exec_count` adds one for each batch that actually ran. Average batch size is `inference_count` divided by `inference_exec_count`. A batch that fails is one execution, and each of its requests that then runs alone is one more, so failing batches lower the average. The queue time of those requests includes the failed batch.

| Name | Type | Meaning |
|---|---|---|
| `inference_request_success` | counter | Requests that returned a result |
| `inference_request_failure` | counter | Failures, labeled with `reason` |
| `inference_count` | counter | Sum of batch sizes |
| `inference_exec_count` | counter | Batches actually executed |
| `inference_pending_request_count` | gauge | Requests waiting to run |
| `inference_request_duration_us` | counter | Cumulative end-to-end time, in microseconds |
| `inference_queue_duration_us` | counter | Cumulative time waiting to run, in microseconds |
| `inference_compute_infer_duration_us` | counter | Cumulative ONNX Runtime run time, in microseconds |
| `inference_model_ready` | gauge | `1` when that version is `READY`, otherwise `0` |
| `inference_model_reload_failure` | counter | New model files that could not load while the old model kept serving. It is not in the snapshot |
| `inference_request_seconds` | histogram | Time from entering the queue to the end of the run, for requests that returned a result |
| `inference_queue_seconds` | histogram | Time waiting to run, for the same requests |
| `inference_run_seconds` | histogram | ONNX Runtime run time of each executed batch, also of a failed one |
| `inference_batch_size` | histogram | Rows in each executed batch that returned a result. A request to a model that does not batch counts as 1 |
| `inference_model_load_seconds` | gauge | Time that the last successful load of that version took, with the warm-up run if there was one |
| `inference_queue_capacity` | gauge | Requests that may wait for each model version. It has no labels |
| `inference_inflight_bytes` | gauge | Request bytes that are reserved for REST, gRPC, and NATS now. It has no labels |
| `inference_inflight_bytes_limit` | gauge | `maxInflightBytes`. It has no labels |

The series that end in `_us` are counters of microseconds. The histograms that end in `_seconds` count seconds. Of the histograms, only the request time is in the snapshot. Each model version that serves has about 75 series.

The time to read a request body, to decode it, and to send the reply is in no series.

### Queries

The time within which 95% of the requests of each model finish:

```promql
histogram_quantile(0.95, sum by (model, version, le) (rate(inference_request_seconds_bucket[5m])))
```

How full the queue of each model version is. 1 is full. It can be higher for a moment after a reload, while the old queue runs empty:

```promql
inference_pending_request_count / on (job, instance) group_left () inference_queue_capacity
```

How much of the room for request bytes is reserved, from 0 to 1. A gRPC call reserves `maxPayloadBytes` until its message has arrived, and JSON text counts twice. What happens to a request that does not fit is in [Configuration](configuration.md#request-limits):

```promql
inference_inflight_bytes / inference_inflight_bytes_limit
```

### Failure reasons

`reason` is one of four labels:

| `reason` | When |
|---|---|
| `REJECTED` | The queue is full, or the request timed out while waiting |
| `CANCELED` | The caller canceled |
| `BACKEND` | ONNX Runtime returned an error |
| `OTHER` | Any other failure of a selected version |

An unknown model name does not create a series. The Go process series stay. They describe this container. `nv_gpu_power_usage`, `nv_gpu_utilization`, and `nv_gpu_memory_*` are published only when NVML loads, which is the CUDA and TensorRT images.

These KServe histogram names are not published: `request_preprocess_seconds`, `request_predict_seconds`, `request_postprocess_seconds`, and `request_explain_seconds`. This engine has no preprocess or explain step.

## Snapshot

Every 10 seconds, and again when a model changes state, the engine publishes one JSON snapshot on `inference.metrics.engines.<serverId>`. The interval is `metricsInterval`. Core NATS, no reply. A subscriber that is down drops the sample. The device does not store it.

The dashboard subscribes to `inference.metrics.engines.`. There is no queue group, so two dashboards both receive every snapshot. The document uses schema `1` and the counter names above. It carries server live and ready, and `nats_connected`. It also carries each model's state and reason. `execution_providers` is the provider chain in the order the process appended it. `ort_version` is the ONNX Runtime version of the loaded library. An empty array and an empty string mean that library did not load. It does not carry tensors.

An engine of version 0.1.1 does not send the fields below, so a reader must accept a snapshot without them:

| Field | Place | Meaning |
|---|---|---|
| `inference_request_seconds_le` | engine | Upper bounds of the request time histogram, in seconds, without `+Inf` |
| `inference_request_seconds_bucket` | model | Requests that finished within each bound, and then all of them. The counts are cumulative |
| `inference_model_load_seconds` | model | As above. It is absent until the version was loaded once |
| `inference_queue_capacity` | engine | As above |
| `inference_inflight_bytes`, `inference_inflight_bytes_limit` | engine | As above, at the moment of the snapshot |

How `serverId` is chosen is described in [configuration](configuration.md).
