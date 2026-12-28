package main

import (
	"os"
	"path/filepath"

	"github.com/Datasance/license-gen/gomod"
)

// geistVersion is the version in the font files under dashboard/internal/page/assets/fonts.
const geistVersion = "1.900"

func buildInventory(repo string) ([]Component, Component, error) {
	pins, err := parsePins(
		filepath.Join(repo, "scripts/build-onnxruntime.sh"),
		filepath.Join(repo, "go.mod"),
		filepath.Join(repo, "dashboard/go.mod"),
	)
	if err != nil {
		return nil, Component{}, err
	}
	mods, err := gomod.Collect(repo, []gomod.Set{
		{Required: productClosures()[:1], Tests: testClosures()[:1]},
		{Dir: "dashboard", Required: productClosures()[1:], Tests: testClosures()[1:]},
	}, gomod.Options{PropPrefix: propPrefix, Skip: []string{engineModule, dashboardModule}})
	if err != nil {
		return nil, Component{}, err
	}

	goLicense, err := readNotice(repo, "go-bsd.txt")
	if err != nil {
		return nil, Component{}, err
	}

	byRef := map[string]*Component{}
	var order []string
	add := func(c Component) {
		if prev, ok := byRef[c.Ref]; ok {
			prev.Closures = uniqueStrings(append(prev.Closures, c.Closures...))
			if scopeRank(c.Scope) > scopeRank(prev.Scope) {
				prev.Scope = c.Scope
				prev.Relation = c.Relation
			}
			if prev.Note == "" {
				prev.Note = c.Note
			}
			return
		}
		cp := c
		byRef[c.Ref] = &cp
		order = append(order, c.Ref)
	}

	for _, comp := range mods {
		if comp.Name == ortGoModule {
			comp.Note = "Go binding. The shared library is the ONNX Runtime component, loaded at run time."
		}
		add(comp)
	}
	runtimes, err := runtimeComponents(repo, pins)
	if err != nil {
		return nil, Component{}, err
	}
	for _, c := range runtimes {
		add(c)
	}
	add(Component{
		Ref:         "pkg:generic/go@" + pins.Go,
		Type:        "library",
		Name:        "Go",
		Version:     pins.Go,
		PURL:        "pkg:generic/go@" + pins.Go,
		Scope:       scopeRequired,
		License:     "BSD-3-Clause",
		LicenseText: goLicense,
		Closures:    []string{"dashboard", "engine"},
		Relation:    relDepends,
		Note:        "Toolchain pin from go.mod. The SBOM does not record the patch level of the machine that generated it.",
	})

	fontLicense, err := os.ReadFile(filepath.Join(repo, "dashboard/internal/page/assets/fonts/OFL.txt"))
	if err != nil {
		return nil, Component{}, err
	}
	add(Component{
		Ref:         "pkg:github/vercel/geist-font@" + geistVersion,
		Type:        "library",
		Name:        "Geist fonts",
		Version:     geistVersion,
		PURL:        "pkg:github/vercel/geist-font@" + geistVersion,
		Scope:       scopeRequired,
		License:     "OFL-1.1",
		LicenseText: normalizeNewlines(string(fontLicense)),
		Closures:    []string{"dashboard"},
		Relation:    relDepends,
		Note:        "Geist and Geist Mono, embedded in the dashboard. The license is also staged as /licenses/Geist-OFL.txt.",
	})

	comps := make([]Component, 0, len(order))
	for _, ref := range order {
		comps = append(comps, *byRef[ref])
	}
	sortComponents(comps)
	subject := Component{
		Ref:     "pkg:golang/" + engineModule,
		Type:    "application",
		Name:    "ai-inference-onnx",
		Version: "NOASSERTION",
		PURL:    "pkg:golang/" + engineModule,
		Scope:   scopeRequired,
		License: "EPL-2.0",
		Note:    "Source tree. This document describes the engine module, the dashboard module, and the runtime pins. It does not describe one image.",
	}
	return comps, subject, nil
}

func readNotice(repo, name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(repo, "licensegen/notice", name))
	if err != nil {
		return "", err
	}
	return normalizeNewlines(string(raw)), nil
}
func scopeRank(scope string) int {
	switch scope {
	case scopeRequired:
		return 2
	case scopeOptional:
		return 1
	default:
		return 0
	}
}
