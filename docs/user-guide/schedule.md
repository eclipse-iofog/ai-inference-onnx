---
title: How a request is scheduled
description: How the per-model queue, the execution slots and batching decide when a request runs, and when it gets a 503 or a 504.
audience: developer
---

# How a request is scheduled

Each selected model version has one queue and one or more execution slots. A slot runs one batch at a time. The queue holds the requests that are waiting for a slot. A batch inside a slot is not counted in the queue. On the CPU, a model has by default as many slots as the container may use cores. On an accelerator it has one.

The defaults are queue capacity 8, batch delay 0, intra-op threads 1, and inter-op threads 1. The payload ceiling is 32 MiB. The keys are in [Configuration](../reference/configuration.md). The same rules as a lookup are in [Scheduling](../reference/scheduling.md).

## When two requests share a batch

A model is batchable when every input and every output has a dynamic leading dimension. Metadata shows that dimension as `-1`. The client still sends a concrete leading length. That length is the row count of the request.

The batch cap is `max_batch_size` from [Write config.pbtxt](config-pbtxt.md). When the model file omits it, the cap is 1. `0`, and any model that is not batchable, runs each request as sent. The `add` model has fixed shapes, so each call runs alone.

Two waiting requests share a batch when all of the following hold:

- The model is batchable and the cap is greater than 0.
- The input names and datatypes match.
- Every dimension after the leading dimension is equal.
- The sum of the leading lengths fits in the cap.

The server stacks them on axis 0, in arrival order, runs the stack once, and splits the outputs back by row. A request that does not fit the request at the head of the queue waits for the next batch.

When the runtime fails a batch, or the outputs cannot be split by request, the server runs each of its requests alone, one after another. A request that the model rejects then fails with its own error, and the others get their results, later than usual because the runs share one slot. The log has a `warn` line `batch` with `"retry":"alone"`. When most batches of a model fail this way, set its `max_batch_size` to 1. The model may not support batches although its dimensions say so.

## When the batch runs

A batch is formed when a slot is free. While every slot is taken, requests wait and can share the next batch.

A delay of 0 runs the formed batch immediately. A full batch runs immediately. A batch that cannot grow, because the next request does not fit, runs immediately.

A delay above 0 waits, measured from the oldest request in the batch, until the batch is full or the delay elapses. The server delay is `BATCH_DELAY_US`. A model file that sets `dynamic_batching.max_queue_delay_microseconds` uses that value instead.

`priority` is accepted and does not change this order.

## What the caller sees

| Situation | HTTP | What you do |
|---|---|---|
| The queue already holds `QUEUE_CAPACITY` requests | 503 | Retry |
| All callers together hold `MAX_INFLIGHT_BYTES` of requests | 503 | Retry after 1 second |
| `timeout` microseconds elapse while the request is still waiting | 504 | Retry, or raise the timeout |
| The model is `LOADING` | 503 | Retry after the load finishes |
| The model was replaced by a different one while the request waited | 503 | Read the signature again, then retry |
| The model is `UNAVAILABLE` | 503 | Fix the model. The text is the load reason. Retrying fails until then |
| The tensor does not match the signature | 400 | Change the request. Retrying the same body fails again |
| The model name or version is unknown | 404 | Fix the name or the version |

`timeout` is a request parameter, an integer in microseconds. `0`, and an omitted timeout, mean the queue does not expire the request. A request that has entered a slot runs to completion. The timeout applies to the wait, not to the ONNX Runtime run.

When the model is replaced, a waiting request runs on the new one if its inputs and outputs are the same. Otherwise, and when `MODEL_RELOAD` is `close-first`, the caller receives 503 and retries. The batch that was already inside a slot finishes on the old session.

## Parallel runs, threads and the payload

`MODEL_PARALLEL_RUNS` is the number of slots of each model version. `0`, the default, is automatic: on the CPU, the cores the container may use divided by the threads of one run. Set `1` to run one batch at a time. A model file can set its own number, as in [Write config.pbtxt](config-pbtxt.md#set-the-parallel-runs-and-the-threads).

`INTRA_OP_THREADS` is the thread count inside one operator. `INTER_OP_THREADS` is the thread count across operators in one run. Both default to 1. They do not add a slot. Raise `INTRA_OP_THREADS` when one caller needs a faster answer. Keep 1 when several callers or several models are busy at the same time: parallel runs already use the cores.

`MAX_PAYLOAD_BYTES` is the largest infer body, default 32 MiB. A larger body is 400 and is not queued. The same ceiling bounds a NATS suffix. A tensor that fits the signature and exceeds the ceiling has to shrink, or the operator raises the limit and restarts.

## What the metrics count

One success is one request that returned a result. A batch counts as one execution. `inference_count` adds the batch size, which is the sum of the leading lengths. `inference_exec_count` adds one for each batch that ran. Average batch size is `inference_count` divided by `inference_exec_count`. `inference_pending_request_count` is the number of requests waiting for a slot. The names are in [Metrics](../reference/metrics.md). The graphs are in [Read the dashboard](dashboard.md).

The next page is [Call infer on REST](infer-rest.md).
