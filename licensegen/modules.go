package main

import "github.com/Datasance/license-gen/gomod"

const (
	engineModule    = "github.com/eclipse-iofog/ai-inference-onnx"
	dashboardModule = "github.com/eclipse-iofog/ai-inference-onnx/dashboard"
	ortGoModule     = "github.com/microsoft/onnxruntime/go"
)

func productClosures() []gomod.Closure {
	return []gomod.Closure{
		{Name: "engine", Env: []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1"}, Pkgs: []string{"./cmd/inference"}},
		{Name: "dashboard", Env: []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}, Pkgs: []string{"./..."}},
	}
}

func testClosures() []gomod.Closure {
	return []gomod.Closure{
		{Name: "test-engine", Env: []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1"}, Pkgs: []string{"./..."}, Test: true, AllowErrors: true},
		{Name: "test-dashboard", Env: []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}, Pkgs: []string{"./..."}, Test: true, AllowErrors: true},
	}
}
