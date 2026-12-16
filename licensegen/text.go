package main

import "github.com/Datasance/license-gen/sbom"

// onnxDoc is the SBOM document for subject and comps, with this repository's prose.
func onnxDoc(subject Component, comps []Component) sbom.Doc {
	return sbom.Doc{
		Subject:    subject,
		Components: comps,
		Namespace:  "https://github.com/eclipse-iofog/ai-inference-onnx/sbom/",
		PropPrefix: propPrefix,
		Text: sbom.Text{
			Generator: "licensegen",
			Intro: []string{
				"This file describes the **source tree**: the Go modules the engine and the dashboard compile, and the ONNX Runtime and provider SDK versions each image is built from. It is not the SBOM of one image. The pushed engine image carries a registry attestation. A GitHub release ships one CycloneDX file and one SPDX file for each CPU runtime archive. Those files add the file hashes. Publishing a runtime image writes the pair next to that architecture's digest.",
				"`sbom.cdx.json` and `sbom.spdx.json` list required and optional components that have a version. They omit excluded modules, which are not compiled into a shipped binary. They also omit components that have no version of their own. Those stay in the inventory below and in `LICENSE-3RD-PARTY.md`.",
				"Container image attestations are not in this document.",
			},
			Scopes: map[string]string{
				scopeRequired: "Compiled into the engine or the dashboard, or built into a runtime image",
				scopeOptional: "Compiled into tests only",
				scopeExcluded: "Present in `go list -m all` and compiled into nothing here",
			},
			Sections: []sbom.Section{{
				Title: "Runtime pins",
				Paragraphs: []string{
					"Versions are read from `scripts/build-onnxruntime.sh`. The engine loads `libonnxruntime.so.<version>` at run time and does not link it. Provider SDK libraries ship in the engine image. The runtime image is the ONNX Runtime library built against that SDK. `tensorrt13` uses a different TensorRT, CUDA, and cuDNN pin on arm64 than on amd64.",
					"ONNX Runtime is MIT. `licenses/LICENSE` and `licenses/ThirdPartyNotices.txt` ship in the runtime image. CUDA, cuDNN, and TensorRT use the NVIDIA license texts recorded below. The CUDA runtime license is also staged as `/licenses/cuda-cudart-LICENSE`. OpenVINO is Apache-2.0. MIGraphX is the MIT text from the ROCm tree, and those license files are copied to `/licenses`. Qualcomm QNN is the Qualcomm AI Stack license, staged as `/licenses/Qualcomm_LICENSE.pdf`.",
				},
			}},
			NotClaimed: []string{
				"No hash of a built engine binary or of `libonnxruntime`.",
				"No file-level analysis of Go module contents. SPDX `filesAnalyzed` is false.",
				"The subject version is `NOASSERTION` because this file describes the tree, not a release tag.",
				"Timestamps are the Unix epoch so a regeneration of an unchanged tree is byte-identical.",
			},
			NoticesIntro: []string{
				"This file is the license text for components in `SBOM.md`. A GitHub release ships one CycloneDX file and one SPDX file for each CPU runtime archive. The CUDA runtime license is also staged as `/licenses/cuda-cudart-LICENSE`. The Qualcomm AI Stack license is also staged as `/licenses/Qualcomm_LICENSE.pdf`.",
			},
		},
	}
}
