package generator

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func fixtureOptions(t *testing.T) Options {
	out := t.TempDir()
	return Options{
		SpecPath:     filepath.Join("testdata", "openapi.json"),
		ManifestDir:  filepath.Join("testdata", "resources"),
		ClientOut:    filepath.Join(out, "client.go"),
		ResourcesDir: out,
	}
}

// TestGolden compares the generator output for the widget fixture, which
// exercises every manifest feature, with testdata/golden. Run with -update
// after an intended change.
func TestGolden(t *testing.T) {
	opts := fixtureOptions(t)
	res, err := Generate(opts)
	if err != nil {
		t.Fatal(err)
	}
	golden := map[string]string{
		opts.ClientOut: "client.go.golden",
		filepath.Join(opts.ResourcesDir, "zz_generated_widget.go"):             "zz_generated_widget.go.golden",
		filepath.Join(opts.ResourcesDir, "zz_generated_widget_data_source.go"): "zz_generated_widget_data_source.go.golden",
		filepath.Join(opts.ResourcesDir, "zz_generated_resources.go"):          "zz_generated_resources.go.golden",
		filepath.Join(opts.ResourcesDir, "widget_hooks.go"):                    "widget_hooks.go.golden",
	}
	if len(res.Files) != len(golden) {
		t.Errorf("generated %d files, want %d", len(res.Files), len(golden))
	}
	for path, name := range golden {
		got, ok := res.Files[path]
		if !ok {
			t.Errorf("missing output %s", name)
			continue
		}
		gp := filepath.Join("testdata", "golden", name)
		if *update {
			if err := os.MkdirAll(filepath.Dir(gp), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(gp, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(gp)
		if err != nil {
			t.Fatalf("%v (run go test ./internal/generator -update)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from golden; run go test ./internal/generator -update and review the diff", name)
		}
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "owner (relation)") {
		t.Errorf("expected a note about the skipped owner relation, got:\n%s", joined)
	}
}

// TestGoldenCompiles builds the golden widget files inside the real
// resources package through a go build overlay, so every generator feature
// is type-checked against the runtime helpers.
func TestGoldenCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	g := func(name string) string {
		p, _ := filepath.Abs(filepath.Join("testdata", "golden", name))
		return p
	}
	hooks := filepath.Join(t.TempDir(), "widget_hooks.go")
	if err := os.WriteFile(hooks, []byte("package resources\n\ntype widgetHooks struct{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overlay := map[string]map[string]string{"Replace": {
		filepath.Join(root, "internal", "client", "zz_golden_widget_client.go"):         g("client.go.golden"),
		filepath.Join(root, "internal", "resources", "zz_golden_widget.go"):             g("zz_generated_widget.go.golden"),
		filepath.Join(root, "internal", "resources", "zz_golden_widget_data_source.go"): g("zz_generated_widget_data_source.go.golden"),
		filepath.Join(root, "internal", "resources", "zz_golden_widget_hooks.go"):       hooks,
	}}
	b, _ := json.Marshal(overlay)
	op := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(op, b, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "vet", "-overlay", op, "./internal/resources/")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("golden output does not compile: %v\n%s", err, out)
	}
}

func TestSnakeAndGoName(t *testing.T) {
	cases := map[string][2]string{
		"projectId":        {"project_id", "ProjectID"},
		"appNamePrefix":    {"app_name_prefix", "AppNamePrefix"},
		"isDefault":        {"is_default", "IsDefault"},
		"databaseUrl":      {"database_url", "DatabaseURL"},
		"sshKeyId":         {"ssh_key_id", "SSHKeyID"},
		"publishDirectory": {"publish_directory", "PublishDirectory"},
	}
	for in, want := range cases {
		s := snake(in)
		if s != want[0] || goName(s) != want[1] {
			t.Errorf("%s: got %s/%s", in, s, goName(s))
		}
	}
}

func TestManifestRejectsUnknownKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(p, []byte("name: x\nid_field: xId\nopertions: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(p); err == nil {
		t.Fatal("typo in a manifest key was accepted")
	}
}

func TestFollowUpUpdateRequired(t *testing.T) {
	dir := t.TempDir()
	m := "name: widget\nid_field: widgetId\noperations:\n  create: { procedure: widget.create }\n  read: { procedure: widget.one }\n  update: { procedure: widget.update }\n  delete: { procedure: widget.remove }\nattributes:\n  health: { exclude: true }\n  createdAt: { computed: true }\n  status: { computed: true }\n  replicas: { server_default: true }\n  enabled: { server_default: true }\n  tags: { exclude: true }\n  password: { exclude: true }\n"
	if err := os.WriteFile(filepath.Join(dir, "widget.yaml"), []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := fixtureOptions(t)
	opts.ManifestDir = dir
	_, err := Generate(opts)
	if err == nil || !strings.Contains(err.Error(), "follow_up_update") {
		t.Fatalf("want follow_up_update error, got %v", err)
	}
}
