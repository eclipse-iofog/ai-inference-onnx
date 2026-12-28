---
title: Scheduling reference
description: The per-model queue, batch cap, batch delay, thread counts and payload limit, and how each one changes a request.
audience: operator
---

# Scheduling reference

Each selected model version has one queue and one or more execution slots. A slot runs one batch at a time. The queue holds the requests waiting for a slot. A batch inside a slot is not counted in the queue. Replicas do not share a queue. The worked explanation is in [How a request is scheduled](../user-guide/schedule.md).

| Setting | Default | Effect |
|---|---|---|
| `max_batch_size` in the model file | 1 when the model is batchable, otherwise the tensor is run as sent | Cap on the sum of leading lengths in one batch. `0` runs each request as sent |
| `BATCH_DELAY_US` | `0` | Server delay, in microseconds, when the model file omits its own |
| `dynamic_batching.max_queue_delay_microseconds` | The server delay | That model's delay. `0` runs a lone request immediately |
| `QUEUE_CAPACITY` | `8` | Waiting requests per version. The next request is 503, `request queue for this model is full` |
| `MODEL_PARALLEL_RUNS` | `0`, automatic | Execution slots of each model version whose model file does not say. See [Parallel runs](#parallel-runs) |
| `instance_group.count` in the model file | The server setting | Execution slots of that model's versions |
| `INTRA_OP_THREADS` | `1` | Threads inside one operator, for models whose model file does not say. `0` uses every core |
| `intra_op_thread_count` in the model file | The server setting | Threads inside one operator for that model |
| `INTER_OP_THREADS` | `1` | Threads across operators in one run. This does not add a slot |
| `MAX_INFLIGHT_BYTES` | 128 MiB | Request bytes of all callers together. The next request is 503, `server is busy with other requests`. See [Request limits](configuration.md#request-limits) |
| `MAX_PAYLOAD_BYTES` | 32 MiB | Largest infer body. A larger body is 400, `request body is larger than the payload limit`, and is not queued |
| Request `timeout` | `0` | Microseconds to wait in the queue. `0` does not expire the request. Elapsed is 504, `request timeout elapsed while waiting in the queue` |

A model is batchable when every input and every output has a dynamic leading dimension. Metadata shows that dimension as `-1`. The client sends a concrete leading length.

Two waiting requests share a batch when all of these hold:

- The model is batchable and the cap is greater than 0.
- The input names and datatypes match.
- Every dimension after the leading dimension is equal.
- The sum of the leading lengths fits in the cap.

The server stacks them on axis 0 in arrival order.

A batch is formed when a slot is free. While every slot is taken, requests wait and can share the next batch.

A delay of 0 runs the formed batch immediately. A full batch runs immediately. A batch that cannot grow, because the next request does not fit, runs immediately. A delay above 0 waits from the oldest request in the batch until the batch is full or the delay elapses.

When the runtime fails a batch, or its outputs cannot be split by request, each request runs alone, one after another in the same slot. Only a request that fails alone gets the error.

`priority` is accepted and does not change the order. Preferred batch sizes, priority levels, and preserve-ordering in `dynamic_batching` are unused.

A request inside a slot runs to completion. The timeout applies to the wait. When the model is replaced, a waiting request runs on the new one if its inputs and outputs are the same. Otherwise, and with `modelReload: close-first`, the caller receives 503.

`inference_count` adds the batch size. `inference_exec_count` adds one per batch that ran, also for a batch that failed and for each request that then ran alone. `inference_pending_request_count` is the number of requests waiting for a slot. The names are in [Metrics](metrics.md).

## Parallel runs

The slots of one model version share one session, so the model is in memory once. Each active run needs its own working memory. While a replaced model finishes its last runs, the new one already starts its own.

| Provider | Automatic number of slots |
|---|---|
| CPU | The cores the container may use, divided by the intra-op threads of the model, and at least 1. A CPU limit is rounded up to whole cores |
| CPU, with `0` intra-op threads | 1, because one run already uses every core |
| Any accelerator | 1 |

`MODEL_PARALLEL_RUNS=1` runs one batch at a time for every model whose file has no `instance_group`. The log line of a model that becomes `READY` has `parallel_runs` and `intra_op_threads`. It is a `warn` line with a `warning` when more threads can be busy at a time than there are cores. The slots of a version share the intra-op threads, so that number is the slots plus the threads, minus 1.

More slots help when several callers use a model at the same time. More threads make one call faster, and can slow down other models that run at the same time. With more than one thread, a waiting thread stays awake for 200 microseconds before it sleeps.
