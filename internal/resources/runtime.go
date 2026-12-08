// Package resources holds the generated resources and data sources
// (zz_generated_*.go), their hand-written hooks (*_hooks.go) and the runtime
// helpers the generated code calls.
package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// ProviderData is what provider.Configure hands to every resource and data
// source.
type ProviderData struct {
	Client           *client.Client
	ProviderVersion  string
	DokployVersion   string
	IsCloud          bool
	OrganizationID   string
	OrganizationName string
}

// HookContext is passed to every hook call.
type HookContext struct {
	Client *client.Client
	Data   *ProviderData
}

// Hook points. A resource's hooks type (declared in <res>_hooks.go)
// implements any subset of these; the generated code type-asserts for each.
// M is the resource model, R the typed read response from oapi-codegen.

// BeforeCreate may mutate the create request body.
type BeforeCreateHook[M any] interface {
	BeforeCreate(ctx context.Context, hc *HookContext, plan *M, body map[string]any) diag.Diagnostics
}

// AfterCreate runs after create (and the follow-up update), before the
// deploy and the final read. raw is the create response body.
type AfterCreateHook[M any] interface {
	AfterCreate(ctx context.Context, hc *HookContext, plan *M, id string, raw []byte) diag.Diagnostics
}

// CreateLookupHook finds the created object for resources with
// create.lookup_created, whose create procedure returns no body on Dokploy
// releases up to v0.31.x. ExistingIDs runs before create so an identical
// object created concurrently is not picked.
type CreateLookupHook[M any] interface {
	ExistingIDs(ctx context.Context, hc *HookContext, plan *M) (map[string]bool, error)
	FindCreated(ctx context.Context, hc *HookContext, plan *M, existing map[string]bool) (string, error)
}

// ModifyPlan runs at the end of the generated ModifyPlan. plan is nil on
// destroy, state is nil on create. Changes to plan are written back.
type ModifyPlanHook[M any] interface {
	ModifyPlan(ctx context.Context, hc *HookContext, plan, state, config *M, resp *resource.ModifyPlanResponse)
}

// BeforeUpdate may mutate the update request body before it is sent.
type BeforeUpdateHook[M any] interface {
	BeforeUpdate(ctx context.Context, hc *HookContext, plan, state, config *M, body map[string]any) diag.Diagnostics
}

// AfterUpdate runs after the update call (and move), before deploy and the
// final read.
type AfterUpdateHook[M any] interface {
	AfterUpdate(ctx context.Context, hc *HookContext, plan, state, config *M) diag.Diagnostics
}

// AfterDeploy runs in Update after the deploy step (res is zero when no
// deploy ran) and before the final read. Its errors are reported after the
// state is saved, so changes it makes to plan are kept.
type AfterDeployHook[M any] interface {
	AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *M, res hooks.DeployResult) diag.Diagnostics
}

// AfterRead runs after the read response was mapped into state.
type AfterReadHook[M any, R any] interface {
	AfterRead(ctx context.Context, hc *HookContext, state *M, resp *R) diag.Diagnostics
}

// BeforeDelete runs before the delete call. Returning an error aborts it.
type BeforeDeleteHook[M any] interface {
	BeforeDelete(ctx context.Context, hc *HookContext, state *M) diag.Diagnostics
}

// DataSourceAfterRead is AfterRead for a data source model.
type DataSourceAfterReadHook[M any, R any] interface {
	DataSourceAfterRead(ctx context.Context, hc *HookContext, state *M, resp *R) diag.Diagnostics
}

const deployFailedKey = "deploy_failed"

type privateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// deployFailed reports whether the last deploy Terraform ran failed. It
// lives in private state so a status seeded from Dokploy never plans one.
func deployFailed(ctx context.Context, p privateGetter) bool {
	b, _ := p.GetKey(ctx, deployFailedKey)
	return string(b) == "true"
}

const managedKey = "managed"

// managedByTerraform is false for an imported object until its first apply.
func managedByTerraform(ctx context.Context, p privateGetter) bool {
	b, _ := p.GetKey(ctx, managedKey)
	return string(b) == "true"
}

func setManagedByTerraform(ctx context.Context, p privateSetter) diag.Diagnostics {
	return p.SetKey(ctx, managedKey, []byte("true"))
}

func setDeployFailed(ctx context.Context, p privateSetter, failed bool) diag.Diagnostics {
	return p.SetKey(ctx, deployFailedKey, []byte(strconv.FormatBool(failed)))
}

func providerDataFrom(data any, diags *diag.Diagnostics) *ProviderData {
	if data == nil {
		return nil
	}
	pd, ok := data.(*ProviderData)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *resources.ProviderData, got %T", data))
		return nil
	}
	return pd
}

func known(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }

// apiValue converts a known Terraform value to its JSON request form.
func apiValue(v attr.Value) (any, bool) {
	if !known(v) {
		return nil, false
	}
	switch t := v.(type) {
	case types.String:
		return t.ValueString(), true
	case types.Bool:
		return t.ValueBool(), true
	case types.Int64:
		return t.ValueInt64(), true
	case types.Float64:
		return t.ValueFloat64(), true
	case types.List:
		out := make([]string, 0, len(t.Elements()))
		for _, e := range t.Elements() {
			s, ok := e.(types.String)
			if !ok || !known(s) {
				return nil, false
			}
			out = append(out, s.ValueString())
		}
		return out, true
	}
	return nil, false
}

func putValue(body map[string]any, key string, v attr.Value) {
	if val, ok := apiValue(v); ok {
		body[key] = val
	}
}

type updateRule struct {
	// clearable attributes are not read back, so removing them from the
	// config must be sent explicitly.
	clearable bool
	nullable  bool
	defaulted bool
}

// putUpdate implements the partial update rule: send what is configured (or
// defaulted); send null/zero only when a non-computed value was removed.
func putUpdate(body map[string]any, key string, plan, config, state attr.Value, rule updateRule) {
	if known(plan) && (!config.IsNull() || rule.defaulted) {
		putValue(body, key, plan)
		return
	}
	if rule.clearable && config.IsNull() && known(state) {
		if rule.nullable {
			body[key] = nil
			return
		}
		switch state.(type) {
		case types.String:
			body[key] = ""
		case types.List:
			body[key] = []string{}
		}
	}
}

// emptyAsNull reads an empty value as null unless the prior value was empty
// too: Dokploy keeps "" (or [] / an empty dotenv) for cleared fields, which
// would otherwise diff against an attribute left out of the config.
func emptyAsNull[T attr.Value](read, prior T) T {
	if !isEmpty(read) || (known(prior) && isEmpty(prior)) {
		return read
	}
	var null attr.Value
	switch any(read).(type) {
	case types.String:
		null = types.StringNull()
	case types.Map:
		null = types.MapNull(types.StringType)
	case types.List:
		null = types.ListNull(types.StringType)
	default:
		return read
	}
	return null.(T)
}

func isEmpty(v attr.Value) bool {
	if !known(v) {
		return false
	}
	switch t := v.(type) {
	case types.String:
		return t.ValueString() == ""
	case types.Map:
		return len(t.Elements()) == 0
	case types.List:
		return len(t.Elements()) == 0
	}
	return false
}

// appNamePrefixFromRead keeps the configured prefix while appName is still
// built from it, so a prefix that itself ends in "-xxxxxx" survives a
// refresh; otherwise (import, UI rename) it derives the prefix.
func appNamePrefixFromRead(prior types.String, appName string) types.String {
	if known(prior) && hooks.AppNameHasPrefix(appName, prior.ValueString()) {
		return prior
	}
	return types.StringValue(hooks.StripAppNameSuffix(appName))
}

// fillFromRead completes a full-replace update body with the last read
// values of every update input the body does not already carry.
func fillFromRead(body map[string]any, raw []byte, updateKeys []string) error {
	var current map[string]any
	if err := json.Unmarshal(raw, &current); err != nil {
		return fmt.Errorf("decoding current object for full-replace update: %w", err)
	}
	for _, k := range updateKeys {
		if _, ok := body[k]; ok {
			continue
		}
		if v, ok := current[k]; ok {
			body[k] = v
		}
	}
	return nil
}

func createReturnedNothing(raw []byte) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "true", "false":
		return true
	}
	return false
}

// idFromResponse finds the created object's id at path (dot separated,
// relative to the response root).
func idFromResponse(raw []byte, path, idField string) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", fmt.Errorf("decoding create response: %w", err)
	}
	if path != "" {
		for _, seg := range strings.Split(path, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				return "", fmt.Errorf("create response has no %q object", path)
			}
			v = m[seg]
		}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", fmt.Errorf("create response is not an object; the procedure may not return the created row yet")
	}
	id, ok := m[idField].(string)
	if !ok || id == "" {
		return "", fmt.Errorf("create response has no %q", idField)
	}
	return id, nil
}

func envFromAPI(raw string, diags *diag.Diagnostics, attrName string) types.Map {
	if hooks.IsUndecryptable(raw) {
		diags.AddError("Environment variables could not be decrypted",
			fmt.Sprintf("Dokploy returned encrypted data for %q. The server's BETTER_AUTH_SECRET or ENCRYPTION_KEY changed after the variables were saved: restore the previous secret, or re-enter the variables in the UI.", attrName))
		return types.MapNull(types.StringType)
	}
	parsed := hooks.ParseDotenv(raw)
	elems := make(map[string]attr.Value, len(parsed))
	for k, v := range parsed {
		elems[k] = types.StringValue(v)
	}
	m, d := types.MapValue(types.StringType, elems)
	diags.Append(d...)
	return m
}

// envToAPI serializes an env map for the request body.
func envToAPI(ctx context.Context, m types.Map, diags *diag.Diagnostics) types.String {
	if m.IsNull() {
		return types.StringNull()
	}
	if m.IsUnknown() {
		return types.StringUnknown()
	}
	values := map[string]string{}
	diags.Append(m.ElementsAs(ctx, &values, false)...)
	s, err := hooks.SerializeDotenv(values)
	if err != nil {
		diags.AddError("Invalid env", err.Error())
		return types.StringNull()
	}
	return types.StringValue(s)
}

func tfString[T ~string](v T) types.String { return types.StringValue(string(v)) }

func tfStringPtr[T ~string](v *T) types.String {
	if v == nil {
		return types.StringNull()
	}
	return types.StringValue(string(*v))
}

func tfBool[T ~bool](v T) types.Bool { return types.BoolValue(bool(v)) }

func tfBoolPtr[T ~bool](v *T) types.Bool {
	if v == nil {
		return types.BoolNull()
	}
	return types.BoolValue(bool(*v))
}

type number interface {
	~int | ~int32 | ~int64 | ~float32 | ~float64
}

func tfFloat64[T number](v T) types.Float64 { return types.Float64Value(float64(v)) }

func tfFloat64Ptr[T number](v *T) types.Float64 {
	if v == nil {
		return types.Float64Null()
	}
	return types.Float64Value(float64(*v))
}

func tfInt64[T number](v T) types.Int64 { return types.Int64Value(int64(v)) }

func tfInt64Ptr[T number](v *T) types.Int64 {
	if v == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*v))
}

func derefString[T ~string](v *T) string {
	if v == nil {
		return ""
	}
	return string(*v)
}

func tfStringList[T ~string](v []T) types.List {
	elems := make([]attr.Value, len(v))
	for i, s := range v {
		elems[i] = types.StringValue(string(s))
	}
	return types.ListValueMust(types.StringType, elems)
}

func tfStringListPtr[T ~string](v *[]T) types.List {
	if v == nil {
		return types.ListNull(types.StringType)
	}
	return tfStringList(*v)
}

// nullUnknownObject makes a nested block safe to store: an unknown block
// becomes null and unknown attributes inside it become null.
func nullUnknownObject(o types.Object, attrTypes map[string]attr.Type) types.Object {
	if o.IsUnknown() {
		return types.ObjectNull(attrTypes)
	}
	if o.IsNull() {
		return o
	}
	vals := o.Attributes()
	out := make(map[string]attr.Value, len(attrTypes))
	for k, t := range attrTypes {
		v, ok := vals[k]
		if !ok || v.IsUnknown() {
			v = nullOf(t)
		}
		out[k] = v
	}
	return types.ObjectValueMust(attrTypes, out)
}

func nullOf(t attr.Type) attr.Value {
	switch t {
	case types.StringType:
		return types.StringNull()
	case types.BoolType:
		return types.BoolNull()
	case types.Int64Type:
		return types.Int64Null()
	case types.Float64Type:
		return types.Float64Null()
	}
	return types.ListNull(types.StringType)
}
