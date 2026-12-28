---
title: Read a reload
description: Which file changes schedule a model load, and how to tell a file change from a load that did not happen.
audience: operator
---

# Read a reload

The platform replaces files on disk. The engine does not accept a load or unload call. Replacing the chosen ONNX file, its `.onnx.data` sibling, or the `knowledge` name file schedules a load of that model. A changed `config.pbtxt` applies too. When it changes only the batch size, the queue delay, or the parallel runs, the new values apply without a load. A changed thread count opens the model again.

## What you observe

1. The model stays `READY`. The new file loads while the old model serves.
2. When the new model can serve, the engine switches to it. No call is refused.
3. The run that has started finishes on the old session. That caller receives its result. The old session closes.

A request that was waiting in the queue runs on the new model when its inputs and outputs are the same. When they differ, or when another version took its place, the caller receives 503 with `model was replaced, send the request again`. Read the signature again before you change the client.

When the new file cannot load, the old model keeps serving. The state stays `READY` and `reason` in the index says what is wrong with the new file. The log has a `warn` line, and `inference_model_reload_failure` goes up by one. The engine tries again when the files change. The old model is only in memory: after a restart with the broken file, the model is `UNAVAILABLE`.

## When the model does not serve during a reload

Both models are in memory until the switch. On a small device, set `MODEL_RELOAD=close-first`. The engine then closes the old session before it opens the new one, and these steps apply:

1. The model becomes `LOADING`. `GET /v2/models/<name>` and infer for that name return 503 with `model is loading`.
2. The batch already inside an execution slot finishes on the old session. The old session closes.
3. The new file loads. `READY` returns when the session opens. A file that cannot load becomes `UNAVAILABLE`, and infer is 503 with the load reason.

The same steps apply with every setting in these cases:

- The `.onnx.data` file was overwritten in place. The old model may still read from it. Write the new file next to it and rename it over the old one. The old model then serves until the switch. Replace the ONNX file the same way, because a model without a file is withdrawn.
- The model was withdrawn: its directory has no ONNX file any more, or the version policy selects no version. The model is then `UNAVAILABLE`.
- A knowledge directory that the model names was removed. The model is then `UNAVAILABLE`.
- The model was not `READY` before.

Other external data files are not watched. Do not overwrite them in place while the model serves.

Infer is 503 for both `LOADING` and `UNAVAILABLE`. The error text tells them apart: `model is loading`, or the load reason. For an `UNAVAILABLE` model, retrying does not help until the index `reason` is clear.

## When the load starts

Two watches run together.

The filesystem watch collapses changes for one model into one load. After the last change for that model, the process waits 100 ms, then loads. Changes that arrive while that load runs are loaded once more, after another quiet period.

Every 30 seconds the process compares identity. Identity is the inode, the size, and the modification time of each selected ONNX file and of its `.onnx.data` sibling when that path is considered. The bytes are not hashed. A replaced file with a new inode or a new size or a new modification time is a new model. A rewrite that keeps all three is the same model, and the session stays open. The batch size, the queue delay, the parallel runs, and the thread count in `config.pbtxt` are compared by value.

The `knowledge` name file is part of identity. The presence of each named directory is part of identity. Rewriting the name file with the same names, while those directories stay, is the same model. Removing a named directory makes the model not ready. Editing a file inside the knowledge directory changes neither identity nor the session.

A directory that appears or disappears under the models root is picked up by the same watches. A name that contains `*` or `>` is rejected and does not become a model.

Models load one after another. A change that arrives while another model loads, also at the start, is picked up when that load ends.

## What to call while it happens

`POST /v2/repository/index` with `{}` shows the result. `READY` with an empty `reason` means the files on disk are served. `READY` with a `reason` means the old model still serves and the new file could not load. The log line `model` with `READY` marks the switch.

`GET /v2/models/<name>/ready` is 200 while a model serves, the old one or the new one. 503 with `model is loading` means still loading. 503 with any other text means the model is `UNAVAILABLE`.

The next page is [Call infer on gRPC](infer-grpc.md).
