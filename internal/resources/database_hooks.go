package resources

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// dbEngine parameterizes the hooks shared by the five database resources.
// Deploys are generated (deploy in the manifests); these hooks own env,
// password changes and the derived connection attributes.
type dbEngine struct {
	name       string
	idField    string
	port       int64
	majorGuard bool
}

var (
	postgresEngine = dbEngine{name: "postgres", idField: "postgresId", port: 5432, majorGuard: true}
	mysqlEngine    = dbEngine{name: "mysql", idField: "mysqlId", port: 3306}
	mariadbEngine  = dbEngine{name: "mariadb", idField: "mariadbId", port: 3306}
	mongoEngine    = dbEngine{name: "mongo", idField: "mongoId", port: 27017}
	redisEngine    = dbEngine{name: "redis", idField: "redisId", port: 6379}
)

// dbModel points at the fields of a generated database model. Fields an
// engine lacks (redis has no database_user) are nil.
type dbModel struct {
	ID, AppName, ApplicationStatus, LastDeploymentStatus       *types.String
	DockerImage                                                *types.String
	DatabaseName, DatabaseUser                                 *types.String
	DatabasePassword, DatabasePasswordWO, DatabaseRootPassword *types.String
	DatabasePasswordWOVersion                                  *types.Int64
	ReplicaSets, AllowMajorUpgrade                             *types.Bool
	Env                                                        *types.Map
	DataVolumeName, InternalHost, InternalConnectionURL        *types.String
	InternalPort                                               *types.Int64
}

func (m dbModel) usesWriteOnly() bool {
	return !m.DatabasePasswordWOVersion.IsNull()
}

// connectionURL is unknown while any part is unknown and null when the
// password is write-only (the URL would put it in state).
func (e dbEngine) connectionURL(m dbModel) types.String {
	if m.usesWriteOnly() {
		return types.StringNull()
	}
	p := hooks.ConnectionParams{Engine: e.name, Port: e.port}
	for _, part := range []struct {
		v   *types.String
		dst *string
	}{{m.AppName, &p.Host}, {m.DatabasePassword, &p.Password}, {m.DatabaseUser, &p.User}, {m.DatabaseName, &p.Database}} {
		if part.v == nil {
			continue
		}
		if part.v.IsUnknown() {
			return types.StringUnknown()
		}
		*part.dst = part.v.ValueString()
	}
	if m.ReplicaSets != nil {
		if m.ReplicaSets.IsUnknown() {
			return types.StringUnknown()
		}
		p.ReplicaSets = m.ReplicaSets.ValueBool()
	}
	if p.Host == "" || p.Password == "" {
		return types.StringNull()
	}
	return types.StringValue(hooks.ConnectionURL(p))
}

func (e dbEngine) afterRead(m dbModel) diag.Diagnostics {
	if appName := m.AppName.ValueString(); appName != "" {
		*m.DataVolumeName = types.StringValue(appName + "-data")
		*m.InternalHost = *m.AppName
	}
	*m.InternalPort = types.Int64Value(e.port)
	*m.InternalConnectionURL = e.connectionURL(m)
	if m.usesWriteOnly() {
		*m.DatabasePassword = types.StringNull()
	}
	if m.LastDeploymentStatus.IsNull() {
		*m.LastDeploymentStatus = seedDeployStatus(m.ApplicationStatus.ValueString())
	}
	return nil
}

func (e dbEngine) modifyPlan(plan, state, config *dbModel, resp *resource.ModifyPlanResponse) {
	if plan == nil {
		return
	}
	// Without a version the URL check below cannot tell the password is
	// write-only, and later rotations would have nothing to bump.
	if config != nil && !config.DatabasePasswordWO.IsNull() && !plan.usesWriteOnly() {
		resp.Diagnostics.AddAttributeError(path.Root("database_password_wo_version"), "Missing database_password_wo_version",
			"Set database_password_wo_version together with database_password_wo, and change it whenever the password changes.")
		return
	}
	if state != nil && e.majorGuard {
		e.checkMajorUpgrade(*plan, *state, resp)
	}
	if plan.usesWriteOnly() {
		*plan.DatabasePassword = types.StringNull()
	}
	*plan.InternalConnectionURL = e.connectionURL(*plan)
}

func (e dbEngine) checkMajorUpgrade(plan, state dbModel, resp *resource.ModifyPlanResponse) {
	p, s := *plan.DockerImage, *state.DockerImage
	if !known(p) || !known(s) || p.Equal(s) {
		return
	}
	newMajor, ok1 := hooks.PostgresMajor(p.ValueString())
	oldMajor, ok2 := hooks.PostgresMajor(s.ValueString())
	if !ok1 || !ok2 || newMajor == oldMajor {
		return
	}
	if plan.AllowMajorUpgrade.ValueBool() {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("docker_image"))
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("docker_image"), "PostgreSQL major version change",
		fmt.Sprintf("Changing %q to %q changes the major version. Postgres cannot open a data directory from another major version, and Dokploy fixed the data mount path when the database was created. Migrate with pg_dump/pg_restore into a new database, or set allow_major_upgrade = true to replace this database with an empty one (the old data volume is kept, not migrated).", s.ValueString(), p.ValueString()))
}

func (e dbEngine) saveEnv(ctx context.Context, hc *HookContext, id string, env types.Map) diag.Diagnostics {
	var diags diag.Diagnostics
	s := envToAPI(ctx, env, &diags)
	if diags.HasError() {
		return diags
	}
	body := map[string]any{e.idField: id, "env": s.ValueString()}
	if err := hc.Client.Mutate(ctx, e.name+".saveEnvironment", body, nil); err != nil {
		diags.AddError(fmt.Sprintf("Error saving dokploy_%s environment variables", e.name), err.Error())
	}
	return diags
}

func (e dbEngine) afterCreate(ctx context.Context, hc *HookContext, plan dbModel, id string) diag.Diagnostics {
	if !known(*plan.Env) {
		return nil
	}
	return e.saveEnv(ctx, hc, id, *plan.Env)
}

func (e dbEngine) afterUpdate(ctx context.Context, hc *HookContext, plan, state dbModel) diag.Diagnostics {
	if plan.Env.IsUnknown() || plan.Env.Equal(*state.Env) {
		return nil
	}
	return e.saveEnv(ctx, hc, state.ID.ValueString(), *plan.Env)
}

// afterDeploy changes passwords once the deploy (if any) is over, whatever
// its result: changePassword only needs a running container. When it
// fails, the old password (or _wo_version) stays in state so the next apply
// retries.
func (e dbEngine) afterDeploy(ctx context.Context, hc *HookContext, plan, state, config dbModel) diag.Diagnostics {
	var diags diag.Diagnostics
	id := state.ID.ValueString()
	if pw, ok := e.newPassword(plan, state, config); ok {
		if d := e.changePassword(ctx, hc, id, pw, ""); d.HasError() {
			diags.Append(d...)
			*plan.DatabasePassword = *state.DatabasePassword
			*plan.DatabasePasswordWOVersion = *state.DatabasePasswordWOVersion
		}
	}
	if plan.DatabaseRootPassword != nil {
		p, s := *plan.DatabaseRootPassword, *state.DatabaseRootPassword
		if known(p) && !p.Equal(s) {
			if d := e.changePassword(ctx, hc, id, p.ValueString(), "root"); d.HasError() {
				diags.Append(d...)
				*plan.DatabaseRootPassword = s
			}
		}
	}
	return diags
}

func (e dbEngine) newPassword(plan, state, config dbModel) (string, bool) {
	p, s := *plan.DatabasePassword, *state.DatabasePassword
	if known(p) && !p.Equal(s) {
		return p.ValueString(), true
	}
	pv, sv := *plan.DatabasePasswordWOVersion, *state.DatabasePasswordWOVersion
	if wo := *config.DatabasePasswordWO; known(wo) && !pv.IsNull() && !pv.Equal(sv) {
		return wo.ValueString(), true
	}
	return "", false
}

func (e dbEngine) changePassword(ctx context.Context, hc *HookContext, id, password, kind string) diag.Diagnostics {
	var diags diag.Diagnostics
	body := map[string]any{e.idField: id, "password": password}
	if kind != "" {
		body["type"] = kind
	}
	err := hc.Client.Mutate(ctx, e.name+".changePassword", body, nil)
	if err == nil {
		return diags
	}
	detail := err.Error()
	if strings.Contains(detail, "No running container") {
		detail = "The database is not running. The password is changed inside its container, so start or redeploy the database in Dokploy and apply again; the change stays pending until then.\n\n" + detail
	}
	diags.AddError(fmt.Sprintf("Error changing the dokploy_%s password", e.name), detail)
	return diags
}
