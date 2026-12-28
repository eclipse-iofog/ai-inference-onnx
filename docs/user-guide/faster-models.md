---
title: Make a model faster
description: Quantize a model to INT8 on your own computer, check the answers, and set threads, batches, and outputs for a CPU node.
audience: developer
---

# Make a model faster

On a CPU node, the model file decides most of the time of a request. This page changes the file first and the settings second. The engine needs no setting to serve an INT8 model.

## What INT8 changes

A quantized model stores its weights as 8-bit integers and computes most layers with them. The file is about a quarter of the size, and the model needs less memory. The answers change slightly, so check them with your own data before you deploy.

One request on one thread of an Intel Xeon at 2.1 GHz, with ONNX Runtime 1.31.0:

| Model | FP32 | INT8 | Method |
|---|---|---|---|
| ResNet-50, 224x224 image | 65 ms | 17 ms | Static |
| MobileNetV2, 224x224 image | 6.3 ms | 3.4 ms | Static |
| Small detector, 640x640 image | 28 ms | 19 ms | Static |
| Text encoder, 128 tokens | 24 ms | 6.4 ms | Dynamic |

That processor has instructions for INT8, called VNNI. Arm processors with the dot-product instructions have the same advantage. An older processor gains less. Measure on the node that will run the model.

These numbers are for the CPU image. An accelerator has its own rules for INT8, and `FP16` can be the better choice there. See [Choose an image and pass a device](devices.md).

## Prepare the tools

Quantization runs on your own computer, once per model file. It does not run on the node.

```bash
python3 -m venv quantize
. quantize/bin/activate
pip install onnxruntime==1.31.0 onnx sympy
```

## Quantize an image model

A model with convolutions needs static quantization. It reads a few real inputs to learn the range of the values in each layer. Save 100 to 500 inputs that look like production, each as one `.npy` file with the exact shape and preprocessing that the model receives. Random values give wrong ranges.

Save this as `quantize_image.py`:

```python
import sys
from pathlib import Path

import numpy as np
from onnxruntime import InferenceSession
from onnxruntime.quantization import CalibrationDataReader, QuantFormat, QuantType, quantize_static
from onnxruntime.quantization.shape_inference import quant_pre_process

source, samples, target = sys.argv[1:4]


class Samples(CalibrationDataReader):
    """Reads one model input from each .npy file."""

    def __init__(self, name, folder):
        self.items = ({name: np.load(path)} for path in sorted(Path(folder).glob("*.npy")))

    def get_next(self):
        return next(self.items, None)


name = InferenceSession(source, providers=["CPUExecutionProvider"]).get_inputs()[0].name
quant_pre_process(source, "prepared.onnx")
quantize_static(
    "prepared.onnx",
    target,
    Samples(name, samples),
    quant_format=QuantFormat.QDQ,
    per_channel=True,
    activation_type=QuantType.QUInt8,
    weight_type=QuantType.QInt8,
)
```

```bash
python quantize_image.py model.onnx samples model-int8.onnx
```

The script is for a model with one input. Keep `QUInt8` for the activations on an x86-64 node. With `QInt8`, the default of the tool, the ResNet-50 above took 43 ms instead of 17 ms.

## Quantize a text model

A transformer model uses dynamic quantization. It needs no samples. Save this as `quantize_text.py`:

```python
import sys

from onnxruntime.quantization import QuantType, quantize_dynamic
from onnxruntime.quantization.shape_inference import quant_pre_process

source, target = sys.argv[1:3]
quant_pre_process(source, "prepared.onnx")
quantize_dynamic("prepared.onnx", target, weight_type=QuantType.QInt8)
```

```bash
python quantize_text.py model.onnx model-int8.onnx
```

## Check the answers

This script runs both files on the same inputs. It prints the time of one run on one thread, and how often both choose the same class. It is for a classifier with one input. For another model, compare what your application uses, such as boxes or text.

Save this as `compare.py`:

```python
import sys
import time
from pathlib import Path

import numpy as np
from onnxruntime import InferenceSession, SessionOptions

first, second, samples = sys.argv[1:4]
inputs = [np.load(path) for path in sorted(Path(samples).glob("*.npy"))]
answers = []
for path in (first, second):
    options = SessionOptions()
    options.intra_op_num_threads = 1
    session = InferenceSession(path, options, providers=["CPUExecutionProvider"])
    name = session.get_inputs()[0].name
    session.run(None, {name: inputs[0]})
    start = time.perf_counter()
    answers.append([session.run(None, {name: item})[0] for item in inputs])
    print(f"{path}: {(time.perf_counter() - start) / len(inputs) * 1000:.1f} ms")
same = [np.array_equal(a.argmax(-1), b.argmax(-1)) for a, b in zip(*answers)]
print(f"same class: {sum(same)} of {len(same)}")
```

```bash
python compare.py model.onnx model-int8.onnx check-samples
```

`check-samples` holds inputs that the quantization did not read. When too many answers differ:

- Add more samples that look like production.
- On an x86-64 processor without VNNI, add `reduce_range=True` to the quantize call. It avoids an overflow in those processors.
- Leave a sensitive layer in FP32 with `nodes_to_exclude=["<node name>"]`. The last layers are the usual ones.

## Serve the new file

Put the INT8 file in a new version directory, so the FP32 file stays on disk:

```text
/models/wafer-defect/1/model.onnx
/models/wafer-defect/2/model.onnx
```

With no config the highest version serves. Its inputs and outputs keep their names and types, so callers change nothing. To go back, remove directory `2`. The rules are in [Choose the ONNX file](choose-onnx-file.md).

## Remove outputs that nobody reads

A request can name the outputs that it wants. The engine then sends only those, but ONNX Runtime still computes all of them. When no caller needs an output, export the model without it.

## Set threads, runs, and batches

| You want | Set |
|---|---|
| Many callers at the same time | Nothing. By default the engine runs one request per core in parallel |
| The shortest time for one caller | `intra_op_thread_count` in `config.pbtxt`. Try 2, then 4, up to the number of cores |
| More requests per second from a model with a dynamic leading dimension | `max_batch_size` in `config.pbtxt`, after you measure that a batch of 8 is faster than 8 single runs. On a CPU it can be slower |

More threads per run leave fewer parallel runs. The fields are in [Write config.pbtxt](config-pbtxt.md), and the rules are in [Scheduling](../reference/scheduling.md).

Send images and other large tensors as bytes, not as JSON numbers. See [Send a binary tensor](binary-tensor.md).

`inference_run_seconds` shows the run time of a model on the node, and `inference_queue_seconds` shows how long requests wait. A long queue time with a short run time means that the node needs more cores or fewer callers. The names are in [Metrics](../reference/metrics.md).

The next page is [Operate the engine](operate.md).
