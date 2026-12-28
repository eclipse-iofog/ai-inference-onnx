---
title: Read the dashboard
description: See which engines and models need attention, and read request rate, failures and time per request for the last 15 minutes.
audience: operator
---

# Read the dashboard

Open port 8080. The dashboard has the pages Overview, Engines, and Models, and one page for each engine. It does not run inference, and it does not read the engine config file. It subscribes to `inference.metrics.engines.>`. There is no queue group, so two dashboards both receive every snapshot.

The engine publishes one JSON snapshot every 10 seconds, and again when a model changes state. The interval is `METRICS_INTERVAL`. Keep it well below 30 seconds, because the dashboard takes an engine as silent after that time. Core NATS, no reply. A subscriber that is down drops the sample. The device does not store it, so a dashboard that has just started has no history.

The figures and graphs cover the last 15 minutes. They need two snapshots of an engine. Until then a figure is a dash. Failed requests count in the average time per request. Durations are milliseconds. Times are in the time zone of the browser. An open page takes new values every 10 seconds and keeps its place. Without scripts, the page reloads every 10 seconds and shows UTC.

If a NATS variable is missing, every page shows `NATS is not configured.` A lost connection shows `NATS is not connected.`, and the values on the page are then the last ones that arrived. That time does not count when the dashboard decides that an engine is silent. `GET /health` is 200 when the dashboard process can answer. An infer path is 404.

## Overview

Start here. **Needs attention** lists what is wrong, the most serious first:

| Entry | Meaning |
|---|---|
| An engine sends no data | No snapshot for 30 seconds. The process stopped, or it lost NATS. |
| An engine has no models | The engine is not ready and its model directory gave no model. |
| A model is unavailable | The model did not load. The entry has the reason. |
| A model fails | ONNX Runtime returned an error for at least one request. |
| A model waits longer than it runs, or rejects requests | The queue is too long for the load. See below. |
| A model was not updated | New files did not load. The model that was loaded before still serves. |

The figures are for all engines together, without those that send no data. The graphs also keep what a silent engine sent before. **Failed** is the share of requests that did not return a result. **Time per request** is the average, split into waiting in the queue and running the model.

**95% finish within** is the time that 95% of the requests with a result did not exceed. It is an estimate from the [request time histogram](../reference/metrics.md), so it lies between two bounds of that histogram, and `>` means longer than the last bound of 30 seconds. An average hides a few slow requests, and this figure shows them. It is a dash when an engine that is too old to report it finished requests in these 15 minutes.

## Engines

One row per engine, with a filter and a search over the engine, application, node, and engine ID. The states are:

| State | Meaning |
|---|---|
| No data | No snapshot for 30 seconds. The engine leaves the pages after 1 hour. |
| Not ready | No model can serve. |
| Overloaded | A model rejected requests in the last 15 minutes, or its requests waited longer than they ran, with an average wait of at least 20 milliseconds. |
| Degraded | A model is unavailable, failed a request, or was not updated. |
| Loading | At least one model is loading, and none of the above applies. |
| Ready | None of the above. |

An engine that restarts gets a new ID. When the platform sets the node, the application, and the microservice name, the new ID replaces the old one once the old one is silent for 30 seconds. Without them the old ID stays as **No data** for 1 hour.

The dashboard keeps at most 1,000 engines and drops a snapshot with more than 1,000 model versions.

## Models

One row per model version. Engines that serve the version are on the same row. The rate, the failures, and the time per request are for these engines together. **Waiting now** is the number of requests in the queue at the newest snapshot.

The replicas do not share a queue. When one engine is overloaded and another with the same model is not, the NATS queue group, or the clients, send too many requests to one process.

## One engine

The page of an engine shows the ONNX Runtime version and the execution providers in the order they are tried. It has four graphs: requests per second, time per request, failed requests, and waiting requests. With more than ten model versions, the ten busiest have their own line and the others share one. A point covers 20 seconds. Point at a graph to read the values. A period with no finished request leaves a gap in the time graphs.

Failed requests have a reason: `REJECTED` (the queue is full, or the request timed out while it waited), `CANCELED` (the caller went away), `BACKEND` (ONNX Runtime returned an error), and `OTHER`. A call to an unknown model name is not counted.

The table below the graphs has one row per model version. **Average batch** is `inference_count` divided by `inference_exec_count` in the last 15 minutes. A model name limits the page to that model.

A long wait with a short run means that the batch size, the delay, the number of parallel runs, or the arrival rate holds requests back. [How a request is scheduled](schedule.md) describes that queue.

**Waiting now** shows the waiting requests and the room in the queue, `QUEUE_CAPACITY`, for example `7 of 8`. **Request memory** is the share of `MAX_INFLIGHT_BYTES` that is reserved for the requests of all models. A request can reserve more than its size, above all on gRPC: see [Request limits](../reference/configuration.md#request-limits). Both are the values at the newest snapshot, so a short peak between two snapshots is not visible. They turn amber at 80%. When the queue or this memory is full, the engine refuses requests with 503, or `UNAVAILABLE` on gRPC. **Load time** is how long the last successful load of the version took, with the warm-up run if there was one.

## Theme

By default the pages follow the light or dark setting of the browser. **Light** and **Dark** are kept in a `theme` cookie for one year. **Auto** removes the cookie.

The dashboard has its own `LOG_LEVEL`, `TLS_ENABLED`, `TLS_CERT`, `TLS_KEY`, and `TLS_CA`. Those settings, and the image name, are in [Configuration](../reference/configuration.md) and [Images](../reference/images.md). The scrape names are in [Metrics](../reference/metrics.md).

The next page is [Make a model faster](faster-models.md).
