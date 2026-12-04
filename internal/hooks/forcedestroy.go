package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// ServiceRef is a service found inside an environment.
type ServiceRef struct {
	Kind string
	ID   string
	Name string
}

func (s ServiceRef) String() string { return fmt.Sprintf("%s %q (%s)", s.Kind, s.Name, s.ID) }

type serviceKind struct {
	key, idField, router, deleteProc string
}

// serviceKinds are the service arrays Dokploy nests in environment objects,
// with the router that reads, deploys and removes each.
var serviceKinds = []serviceKind{
	{"applications", "applicationId", "application", "application.delete"},
	{"compose", "composeId", "compose", "compose.delete"},
	{"postgres", "postgresId", "postgres", "postgres.remove"},
	{"mysql", "mysqlId", "mysql", "mysql.remove"},
	{"mariadb", "mariadbId", "mariadb", "mariadb.remove"},
	{"mongo", "mongoId", "mongo", "mongo.remove"},
	{"redis", "redisId", "redis", "redis.remove"},
	{"libsql", "libsqlId", "libsql", "libsql.remove"},
}

func kindOf(ref ServiceRef) (serviceKind, bool) {
	for _, k := range serviceKinds {
		if k.key == ref.Kind {
			return k, true
		}
	}
	return serviceKind{}, false
}

// ServicesInEnvironment lists the services of one environment object as
// returned by environment.one or inside project.one.
func ServicesInEnvironment(env map[string]any) []ServiceRef {
	var out []ServiceRef
	for _, k := range serviceKinds {
		items, _ := env[k.key].([]any)
		for _, it := range items {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			id, _ := m[k.idField].(string)
			name, _ := m["name"].(string)
			if id != "" {
				out = append(out, ServiceRef{Kind: k.key, ID: id, Name: name})
			}
		}
	}
	return out
}

// ServicesInRaw decodes a single environment (raw JSON) and lists its services.
func ServicesInRaw(raw []byte) ([]ServiceRef, error) {
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	return ServicesInEnvironment(env), nil
}

func DescribeServices(refs []ServiceRef) string {
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = r.String()
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// CancelWait bounds how long force destroy waits for running deployments to
// stop before it gives up on a service; tests shorten it.
var CancelWait = 10 * time.Minute

// ForceDestroy removes refs and what hangs from them in the order the
// server needs: backups (database and volume), then domains, then running
// deployments are cancelled (or waited for), then the services. Every
// removal is confirmed with a read. It stops after the first step that
// fails and reports what is left. Data volumes of databases are kept.
func ForceDestroy(ctx context.Context, c *client.Client, refs []ServiceRef) error {
	type service struct {
		ref  ServiceRef
		kind serviceKind
		raw  map[string]any
	}
	var services []service
	var failed []string
	for _, ref := range refs {
		k, ok := kindOf(ref)
		if !ok {
			failed = append(failed, ref.String()+": unknown service kind")
			continue
		}
		var raw map[string]any
		if err := c.Query(ctx, k.router+".one", map[string]string{k.idField: ref.ID}, &raw); err != nil {
			if !client.IsNotFound(err) {
				failed = append(failed, fmt.Sprintf("%s: %s", ref, err))
			}
			continue
		}
		services = append(services, service{ref, k, raw})
	}
	if len(failed) > 0 {
		return forceDestroyError(failed)
	}

	for _, s := range services {
		for _, id := range idsIn(s.raw, "backups", "backupId") {
			failed = appendErr(failed, fmt.Sprintf("backup %s of %s", id, s.ref), RemoveAndVerify(ctx, c, "backup.remove", "backup.one", "backupId", id))
		}
		var volumeBackups []map[string]any
		if err := c.Query(ctx, "volumeBackups.list", map[string]string{"id": s.ref.ID, "volumeBackupType": s.kind.router}, &volumeBackups); err != nil {
			failed = append(failed, fmt.Sprintf("volume backups of %s: %s", s.ref, err))
		}
		for _, vb := range volumeBackups {
			id, _ := vb["volumeBackupId"].(string)
			failed = appendErr(failed, fmt.Sprintf("volume backup %s of %s", id, s.ref), RemoveAndVerify(ctx, c, "volumeBackups.delete", "volumeBackups.one", "volumeBackupId", id))
		}
	}
	if len(failed) > 0 {
		return forceDestroyError(failed)
	}

	for _, s := range services {
		for _, id := range idsIn(s.raw, "domains", "domainId") {
			failed = appendErr(failed, fmt.Sprintf("domain %s of %s", id, s.ref), RemoveAndVerify(ctx, c, "domain.delete", "domain.one", "domainId", id))
		}
	}
	if len(failed) > 0 {
		return forceDestroyError(failed)
	}

	for _, s := range services {
		if err := stopDeployments(ctx, c, s.kind, s.ref.ID, s.raw); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %s", s.ref, err))
			continue
		}
		failed = appendErr(failed, s.ref.String(), RemoveAndVerify(ctx, c, s.kind.deleteProc, s.kind.router+".one", s.kind.idField, s.ref.ID))
	}
	if len(failed) > 0 {
		return forceDestroyError(failed)
	}
	return nil
}

// RemoveAndVerify calls deleteProc and confirms with readProc that the
// object is gone; some procedures report success without deleting.
func RemoveAndVerify(ctx context.Context, c *client.Client, deleteProc, readProc, idField, id string) error {
	if err := c.Mutate(ctx, deleteProc, map[string]any{idField: id}, nil); err != nil && !client.IsNotFound(err) {
		return err
	}
	err := c.Query(ctx, readProc, map[string]string{idField: id}, nil)
	switch {
	case client.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("checking that it was removed: %w", err)
	}
	return fmt.Errorf("%s reported success but it still exists", deleteProc)
}

// stopDeployments cancels the running deployments of a service (the API
// only can on Dokploy Cloud; elsewhere it rejects the call) and waits until
// none is running, so the service is not deleted under a running build.
func stopDeployments(ctx context.Context, c *client.Client, k serviceKind, id string, raw map[string]any) error {
	if !hasRunningDeployment(raw) {
		return nil
	}
	if err := c.Mutate(ctx, k.router+".cancelDeployment", map[string]any{k.idField: id}, nil); err != nil {
		tflog.Info(ctx, "could not cancel the running deployment, waiting for it", map[string]any{"service": id, "error": err.Error()})
	}
	ctx, cancel := context.WithTimeout(ctx, CancelWait)
	defer cancel()
	interval := PollInitial
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("a deployment was still running after %s; cancel it in Dokploy and destroy again", CancelWait)
		case <-time.After(interval):
		}
		interval = min(interval*3/2, PollMax)
		var current map[string]any
		if err := c.Query(ctx, k.router+".one", map[string]string{k.idField: id}, &current); err != nil {
			if client.IsNotFound(err) {
				return nil
			}
			continue
		}
		if !hasRunningDeployment(current) {
			return nil
		}
	}
}

func hasRunningDeployment(raw map[string]any) bool {
	items, _ := raw["deployments"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["status"] == "running" {
			return true
		}
	}
	return false
}

func idsIn(raw map[string]any, key, idField string) []string {
	items, _ := raw[key].([]any)
	var out []string
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if id, _ := m[idField].(string); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

func appendErr(failed []string, what string, err error) []string {
	if err != nil {
		return append(failed, fmt.Sprintf("%s: %s", what, err))
	}
	return failed
}

func forceDestroyError(failed []string) error {
	return fmt.Errorf("force_destroy could not remove: %s", strings.Join(failed, "; "))
}
