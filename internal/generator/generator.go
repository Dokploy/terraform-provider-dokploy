// Package generator turns openapi/openapi.json plus generator/resources/*.yaml
// into the typed client responses and the Terraform resources.
package generator

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"golang.org/x/tools/imports"
	"gopkg.in/yaml.v3"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

type Options struct {
	SpecPath     string
	ManifestDir  string
	ClientConfig string
	ClientOut    string
	ResourcesDir string
}

// clientConfig lists procedures that need typed outputs besides the ones the
// manifests use (provider configuration, deploy polling).
type clientConfig struct {
	Procedures []string `yaml:"procedures"`
}

type Result struct {
	Files    map[string][]byte
	Warnings []string
}

// Generate renders every output file in memory.
func Generate(opts Options) (*Result, error) {
	manifests, err := LoadManifests(opts.ManifestDir)
	if err != nil {
		return nil, err
	}
	procs := map[string]bool{}
	if opts.ClientConfig != "" {
		b, err := os.ReadFile(opts.ClientConfig)
		if err != nil {
			return nil, err
		}
		var cc clientConfig
		if err := yaml.Unmarshal(b, &cc); err != nil {
			return nil, fmt.Errorf("%s: %w", opts.ClientConfig, err)
		}
		for _, p := range cc.Procedures {
			procs[p] = true
		}
	}
	for _, m := range manifests {
		for _, op := range []*Operation{m.Operations.Create, m.Operations.Read, m.Operations.Update} {
			if op != nil {
				procs[op.Procedure] = true
			}
		}
	}
	procList := make([]string, 0, len(procs))
	for p := range procs {
		procList = append(procList, p)
	}
	clientSrc, warnings, err := GenerateClientTypes(opts.SpecPath, procList)
	if err != nil {
		return nil, err
	}
	res := &Result{Files: map[string][]byte{}, Warnings: warnings}
	res.Files[opts.ClientOut] = []byte(clientSrc)

	gt, err := parseGoTypes(clientSrc)
	if err != nil {
		return nil, err
	}
	spec, err := LoadSpec(opts.SpecPath)
	if err != nil {
		return nil, err
	}

	tmpl, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/*.tmpl")
	if err != nil {
		return nil, err
	}

	var resourcesList, dataSourcesList []string
	for _, m := range manifests {
		rm, err := buildModel(m, spec, gt)
		if err != nil {
			return nil, err
		}
		res.Warnings = append(res.Warnings, rm.Notes...)
		if m.HasResource() {
			src, err := render(tmpl, "resource.go.tmpl", rm)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", m.file, err)
			}
			res.Files[filepath.Join(opts.ResourcesDir, "zz_generated_"+m.Name+".go")] = src
			resourcesList = append(resourcesList, "New"+rm.Camel+"Resource")
		}
		if m.DataSource != nil {
			src, err := render(tmpl, "datasource.go.tmpl", rm)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", m.file, err)
			}
			res.Files[filepath.Join(opts.ResourcesDir, "zz_generated_"+m.Name+"_data_source.go")] = src
			dataSourcesList = append(dataSourcesList, "New"+rm.Camel+"DataSource")
		}
		hooksPath := filepath.Join(opts.ResourcesDir, m.Name+"_hooks.go")
		if _, err := os.Stat(hooksPath); os.IsNotExist(err) {
			src, err := render(tmpl, "hooks.go.tmpl", rm)
			if err != nil {
				return nil, err
			}
			res.Files[hooksPath] = src
		}
	}
	sort.Strings(resourcesList)
	sort.Strings(dataSourcesList)
	reg, err := render(tmpl, "registry.go.tmpl", map[string][]string{"Resources": resourcesList, "DataSources": dataSourcesList})
	if err != nil {
		return nil, err
	}
	res.Files[filepath.Join(opts.ResourcesDir, "zz_generated_resources.go")] = reg
	return res, nil
}

func render(t *template.Template, name string, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, err
	}
	out, err := imports.Process("generated.go", buf.Bytes(), nil)
	if err != nil {
		return nil, fmt.Errorf("formatting %s output: %w\n%s", name, err, numbered(buf.String()))
	}
	return out, nil
}

func numbered(src string) string {
	lines := strings.Split(src, "\n")
	for i := range lines {
		lines[i] = fmt.Sprintf("%4d %s", i+1, lines[i])
	}
	return strings.Join(lines, "\n")
}

var funcs = template.FuncMap{
	"schemaExpr":    func(a *attr, pkg string, ds bool) (string, error) { return a.schemaExpr(pkg, ds) },
	"readExpr":      func(a *attr) string { return a.readExpr() },
	"apiExpr":       func(a *attr, model string) string { return a.apiExpr(model) },
	"nullValue":     func(a *attr) string { return a.nullValue() },
	"defaultValue":  func(a *attr) string { return a.defaultValue() },
	"createDefault": func(a *attr) string { return a.createDefaultLiteral() },
	"quoteList":     quoteList,
	"idExpr": func(rm *resourceModel) (string, error) {
		f, ok := rm.idField()
		if !ok {
			return "", fmt.Errorf("read output %s has no %s field", rm.ReadType, rm.M.IDField)
		}
		if f.Pointer {
			return "tfStringPtr(r." + f.Name + ")", nil
		}
		return "tfString(r." + f.Name + ")", nil
	},
	"moveAttr": func(rm *resourceModel) *attr { return rm.attrByAPI(rm.M.Operations.Move.Attribute) },
	"dsAttr": func(rm *resourceModel, tf string) (*attr, error) {
		for _, a := range rm.DSAttrs {
			if a.TFName == tf {
				return a, nil
			}
		}
		return nil, fmt.Errorf("no data source attribute %s", tf)
	},
	"lookupDesc": func(rm *resourceModel) string {
		l := rm.M.DataSource.Lookup
		var parts []string
		for _, tf := range l.Params {
			parts = append(parts, tf)
		}
		parts = append(parts, l.Match...)
		sort.Strings(parts)
		return strings.Join(parts, " and ")
	},
}

// WriteFiles writes res to disk, skipping files whose content is unchanged,
// and removes generated resource files whose manifest is gone.
func WriteFiles(res *Result, resourcesDir string) error {
	stale, err := filepath.Glob(filepath.Join(resourcesDir, "zz_generated_*.go"))
	if err != nil {
		return err
	}
	for _, p := range stale {
		if _, ok := res.Files[p]; !ok {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	paths := make([]string, 0, len(res.Files))
	for p := range res.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, res.Files[p]) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, res.Files[p], 0o644); err != nil {
			return err
		}
	}
	return nil
}
