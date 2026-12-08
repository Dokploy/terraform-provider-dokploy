package resources

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// fakeDokploy stores created rows and answers create with createBody, as
// Dokploy v0.31.x does with an empty body.
type fakeDokploy struct {
	mu         sync.Mutex
	rows       []map[string]any
	idField    string
	newID      string
	createBody string
	listPath   string
	listWrap   string
	onePath    string
	forget     bool
}

func (f *fakeDokploy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, ".create"):
		var row map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &row)
		row[f.idField] = f.newID
		row["createdAt"] = "2026-12-08T10:00:00.000Z"
		if !f.forget {
			f.rows = append(f.rows, row)
		}
		body := f.createBody
		if body == "row" {
			raw, _ := json.Marshal(row)
			body = string(raw)
		}
		_, _ = w.Write([]byte(body))
	case r.URL.Path == f.listPath:
		var out any = f.rows
		if f.listWrap != "" {
			out = map[string]any{f.listWrap: f.rows}
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.URL.Path == f.onePath:
		for _, row := range f.rows {
			if row[f.idField] == r.URL.Query().Get(f.idField) {
				_ = json.NewEncoder(w).Encode(row)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found","code":"NOT_FOUND"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func runCreate(t *testing.T, f *fakeDokploy, res resource.Resource, model any, got any) error {
	t.Helper()
	ctx := context.Background()
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := client.New(client.Config{URL: srv.URL, APIKey: "k", MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	res.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: &ProviderData{Client: c, OrganizationID: "org"}}, &resource.ConfigureResponse{})

	var sr resource.SchemaResponse
	res.Schema(ctx, resource.SchemaRequest{}, &sr)
	null := tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)
	plan := tfsdk.Plan{Schema: sr.Schema, Raw: null}
	if d := plan.Set(ctx, model); d.HasError() {
		t.Fatal(d)
	}
	req := resource.CreateRequest{Plan: plan, Config: tfsdk.Config{Schema: sr.Schema, Raw: plan.Raw}}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: null}}
	res.Create(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return diagErr(resp.Diagnostics.Errors()[0].Detail())
	}
	if d := resp.State.Get(ctx, got); d.HasError() {
		t.Fatal(d)
	}
	return nil
}

type diagErr string

func (e diagErr) Error() string { return string(e) }

func TestSSHKeyCreateLooksUpWhenResponseIsEmpty(t *testing.T) {
	key := func(id, name, created string) map[string]any {
		return map[string]any{"sshKeyId": id, "name": name, "publicKey": "ssh-ed25519 AAAA", "organizationId": "org", "createdAt": created}
	}
	plan := SSHKeyModel{
		ID: types.StringUnknown(), CreatedAt: types.StringUnknown(), Description: types.StringNull(), LastUsedAt: types.StringUnknown(),
		Name: types.StringValue("deploy"), OrganizationID: types.StringUnknown(), PrivateKey: types.StringValue("priv"), PublicKey: types.StringValue("ssh-ed25519 AAAA"),
	}
	for _, body := range []string{"", "null", "true", "row"} {
		t.Run("body "+body, func(t *testing.T) {
			f := &fakeDokploy{
				idField: "sshKeyId", newID: "new", createBody: body, listPath: "/api/sshKey.all", onePath: "/api/sshKey.one",
				// An identical key that existed before must not be picked even if newer.
				rows: []map[string]any{key("old", "deploy", "2027-01-01T00:00:00.000Z"), key("other", "other", "2026-01-01T00:00:00.000Z")},
			}
			var got SSHKeyModel
			if err := runCreate(t, f, NewSSHKeyResource(), &plan, &got); err != nil {
				t.Fatal(err)
			}
			if got.ID.ValueString() != "new" {
				t.Fatalf("id = %q, want new", got.ID.ValueString())
			}
		})
	}
}

func TestSSHKeyCreateLookupNotFound(t *testing.T) {
	f := &fakeDokploy{idField: "sshKeyId", newID: "new", forget: true, listPath: "/api/sshKey.all", onePath: "/api/sshKey.one"}
	plan := SSHKeyModel{
		ID: types.StringUnknown(), CreatedAt: types.StringUnknown(), Description: types.StringNull(), LastUsedAt: types.StringUnknown(),
		Name: types.StringValue("deploy"), OrganizationID: types.StringUnknown(), PrivateKey: types.StringValue("priv"), PublicKey: types.StringValue("ssh-ed25519 BBBB"),
	}
	var got SSHKeyModel
	err := runCreate(t, f, NewSSHKeyResource(), &plan, &got)
	if err == nil || !strings.Contains(err.Error(), "not found afterwards") {
		t.Fatalf("err = %v", err)
	}
}

func TestDatabaseBackupCreateLooksUpWhenResponseIsEmpty(t *testing.T) {
	backup := func(id, prefix string) map[string]any {
		return map[string]any{"backupId": id, "postgresId": "pg", "destinationId": "dest", "schedule": "0 3 * * *", "prefix": prefix, "database": "app", "databaseType": "postgres", "backupType": "database"}
	}
	plan := DatabaseBackupModel{
		ID: types.StringUnknown(), AppName: types.StringUnknown(), BackupType: types.StringValue("database"), ComposeID: types.StringNull(), CustomName: types.StringNull(),
		Database: types.StringValue("app"), DatabaseType: types.StringValue("postgres"), DestinationID: types.StringValue("dest"), Enabled: types.BoolValue(true),
		IncludeEncryptionKey: types.BoolUnknown(), KeepLatestCount: types.Int64Null(), MariadbID: types.StringNull(), MongoID: types.StringNull(), MysqlID: types.StringNull(),
		PostgresID: types.StringValue("pg"), Prefix: types.StringValue("daily"), Schedule: types.StringValue("0 3 * * *"), ServiceName: types.StringNull(), Metadata: types.MapNull(types.StringType),
	}
	for _, body := range []string{"", "row"} {
		t.Run("body "+body, func(t *testing.T) {
			f := &fakeDokploy{
				idField: "backupId", newID: "new", createBody: body, listPath: "/api/postgres.one", listWrap: "backups", onePath: "/api/backup.one",
				rows: []map[string]any{backup("same", "daily"), backup("weekly", "weekly")},
			}
			var got DatabaseBackupModel
			if err := runCreate(t, f, NewDatabaseBackupResource(), &plan, &got); err != nil {
				t.Fatal(err)
			}
			if got.ID.ValueString() != "new" {
				t.Fatalf("id = %q, want new", got.ID.ValueString())
			}
		})
	}
}

func TestPickCreatedAmbiguousWithoutTimestamps(t *testing.T) {
	_, err := pickCreated("backup", []createdCandidate{{ID: "a"}, {ID: "b"}}, map[string]bool{})
	if err == nil || !strings.Contains(err.Error(), "a, b") {
		t.Fatalf("err = %v", err)
	}
	id, err := pickCreated("SSH key", []createdCandidate{{ID: "a", CreatedAt: "2026-01-01"}, {ID: "b", CreatedAt: "2026-02-01"}}, map[string]bool{})
	if err != nil || id != "b" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
}
