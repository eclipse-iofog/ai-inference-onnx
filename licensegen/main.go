package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Datasance/license-gen/sbom"
)

func main() {
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "fail if committed root documents differ")
	release := flag.Bool("release", false, "write a per-artifact SBOM")
	subjectKind := flag.String("subject", "", "engine or runtime")
	variant := flag.String("variant", "", "runtime variant")
	arch := flag.String("arch", "", "amd64, arm64, or riscv64")
	version := flag.String("version", "", "release version stamped into a per-artifact SBOM")
	stage := flag.String("stage", "", "exported image root or unpacked runtime archive")
	outDir := flag.String("out", "", "directory for per-artifact SBOM files")
	flag.Parse()

	if *check && *release {
		fmt.Fprintln(os.Stderr, "-check and -release are different documents")
		os.Exit(2)
	}
	repo, err := filepath.Abs(*root)
	if err != nil {
		fail(err)
	}
	comps, subject, err := buildInventory(repo)
	if err != nil {
		fail(err)
	}
	if *release {
		if err := writeRelease(repo, comps, *subjectKind, *variant, *arch, *version, *stage, *outDir); err != nil {
			fail(err)
		}
		return
	}
	files, err := rootDocuments(subject, comps)
	if err != nil {
		fail(err)
	}
	if *check {
		if err := checkFiles(repo, files); err != nil {
			fail(err)
		}
		fmt.Println("sbom check passed")
		return
	}
	if err := writeFiles(repo, files); err != nil {
		fail(err)
	}
	fmt.Println("wrote SBOM.md, LICENSE-3RD-PARTY.md, sbom.cdx.json, sbom.spdx.json")
}

func rootDocuments(subject Component, comps []Component) (map[string][]byte, error) {
	return sbom.RootDocuments(onnxDoc(subject, comps))
}

func writeRelease(repo string, comps []Component, kind, variant, arch, version, stage, outDir string) error {
	if kind != subjectEngine && kind != subjectRuntime {
		return fmt.Errorf("-subject must be engine or runtime")
	}
	if variant == "" || arch == "" || version == "" {
		return fmt.Errorf("-variant, -arch, and -version are required")
	}
	if stage == "" || outDir == "" {
		return fmt.Errorf("-stage and -out are required")
	}
	pins, err := parsePins(
		filepath.Join(repo, "scripts/build-onnxruntime.sh"),
		filepath.Join(repo, "go.mod"),
		filepath.Join(repo, "dashboard/go.mod"),
	)
	if err != nil {
		return err
	}
	if kind == subjectRuntime && version != pins.ORTVersion {
		return fmt.Errorf("-version for a runtime SBOM must be %s", pins.ORTVersion)
	}
	subject, selected, err := selectRelease(comps, kind, variant, arch, version)
	if err != nil {
		return err
	}
	subject, selected, err = applyStage(subject, selected, stage, kind, pins)
	if err != nil {
		return err
	}
	cdx, err := sbom.RenderCDX(onnxDoc(subject, selected))
	if err != nil {
		return err
	}
	spdx, err := sbom.RenderSPDX(onnxDoc(subject, selected))
	if err != nil {
		return err
	}
	base, err := releaseBase(kind, version, variant, arch, pins.ORTVersion)
	if err != nil {
		return err
	}
	files := map[string][]byte{
		base + ".cdx.json":  cdx,
		base + ".spdx.json": spdx,
	}
	if err := writeFiles(outDir, files); err != nil {
		return err
	}
	fmt.Printf("wrote %s.cdx.json and %s.spdx.json\n", base, base)
	return nil
}

func writeFiles(dir string, files map[string][]byte) error { return sbom.WriteFiles(dir, files) }

func checkFiles(dir string, files map[string][]byte) error { return sbom.CheckFiles(dir, files) }

func fail(err error) {
	fmt.Fprintf(os.Stderr, "licensegen: %v\n", err)
	os.Exit(1)
}
