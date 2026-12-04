// Command gen regenerates internal/client/zz_generated.go and
// internal/resources/zz_generated_*.go. Run it with `go generate ./...`.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Dokploy/terraform-provider-dokploy/internal/generator"
)

func main() {
	root := flag.String("root", ".", "repository root")
	manifests := flag.String("manifests", "", "manifest directory (default <root>/generator/resources)")
	out := flag.String("out", "", "write resources here instead of <root>/internal/resources (for trying a manifest)")
	check := flag.Bool("check", false, "fail if the generated files are out of date instead of writing them")
	flag.Parse()

	opts := generator.Options{
		SpecPath:     filepath.Join(*root, "openapi", "openapi.json"),
		ManifestDir:  filepath.Join(*root, "generator", "resources"),
		ClientConfig: filepath.Join(*root, "generator", "client.yaml"),
		ClientOut:    filepath.Join(*root, "internal", "client", "zz_generated.go"),
		ResourcesDir: filepath.Join(*root, "internal", "resources"),
	}
	if *manifests != "" {
		opts.ManifestDir = *manifests
	}
	if *out != "" {
		opts.ResourcesDir = *out
		opts.ClientOut = filepath.Join(*out, "zz_generated_client.go.txt")
	}
	res, err := generator.Generate(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(os.Stderr, "gen: note:", w)
	}
	if *check {
		var stale []string
		for p, content := range res.Files {
			old, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(old, content) {
				stale = append(stale, p)
			}
		}
		sort.Strings(stale)
		if len(stale) > 0 {
			fmt.Fprintln(os.Stderr, "gen: out of date, run `make generate`:")
			for _, p := range stale {
				fmt.Fprintln(os.Stderr, "  "+p)
			}
			os.Exit(1)
		}
		return
	}
	if err := generator.WriteFiles(res, opts.ResourcesDir); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}
