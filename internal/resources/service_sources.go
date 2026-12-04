package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// sourceAttr maps one attribute of a source block to its flat API field.
type sourceAttr struct {
	tf, api string
	// def is stored when the API has no value, matching the block default.
	def        string
	noReadback bool
}

// sourceKind is one source block and the sourceType it stands for.
type sourceKind struct {
	block, sourceType string
	attrs             []sourceAttr
}

// blockRef points at a source block field of a model.
type blockRef struct {
	obj   *types.Object
	types map[string]attr.Type
}

func activeSource(kinds []sourceKind, blocks map[string]blockRef) (*sourceKind, types.Object, []string) {
	var found *sourceKind
	var obj types.Object
	var set []string
	for i := range kinds {
		o := *blocks[kinds[i].block].obj
		if o.IsNull() {
			continue
		}
		set = append(set, kinds[i].block)
		if found == nil {
			found, obj = &kinds[i], o
		}
	}
	return found, obj, set
}

// validateOneSource requires exactly one source block in the config.
func validateOneSource(kinds []sourceKind, config map[string]blockRef, resp *resource.ModifyPlanResponse) {
	_, _, set := activeSource(kinds, config)
	if len(set) == 1 {
		return
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k.block
	}
	detail := "none is set"
	if len(set) > 1 {
		detail = strings.Join(set, ", ") + " are set"
	}
	resp.Diagnostics.AddError("Exactly one source block is required",
		fmt.Sprintf("Set exactly one of %s; %s.", strings.Join(names, ", "), detail))
}

// putSource writes the planned source into an update body: sourceType, the
// block's fields, and null for the fields of a previous, different source.
func putSource(kinds []sourceKind, plan, state map[string]blockRef, body map[string]any) {
	kind, obj, _ := activeSource(kinds, plan)
	if kind == nil {
		return
	}
	if state != nil {
		if prev, _, _ := activeSource(kinds, state); prev != nil && prev.block != kind.block {
			for _, a := range prev.attrs {
				body[a.api] = nil
			}
		}
	}
	body["sourceType"] = kind.sourceType
	vals := obj.Attributes()
	for _, a := range kind.attrs {
		v := vals[a.tf]
		if v == nil || v.IsUnknown() {
			continue
		}
		if v.IsNull() {
			body[a.api] = nil
			continue
		}
		if val, ok := apiValue(v); ok {
			body[a.api] = val
		}
	}
}

// readSource sets the block matching the API's sourceType from the flat
// fields and nulls the others, so a source changed in the UI shows as drift.
func readSource(kinds []sourceKind, raw map[string]any, blocks map[string]blockRef, diags *diag.Diagnostics) {
	sourceType, _ := raw["sourceType"].(string)
	for _, k := range kinds {
		ref := blocks[k.block]
		prior := *ref.obj
		if k.sourceType != sourceType {
			*ref.obj = types.ObjectNull(ref.types)
			continue
		}
		var priorVals map[string]attr.Value
		if !prior.IsNull() && !prior.IsUnknown() {
			priorVals = prior.Attributes()
		}
		vals := map[string]attr.Value{}
		for _, a := range k.attrs {
			t := ref.types[a.tf]
			if a.noReadback {
				if v, ok := priorVals[a.tf]; ok && !v.IsUnknown() {
					vals[a.tf] = v
				} else {
					vals[a.tf] = nullOf(t)
				}
				continue
			}
			vals[a.tf] = sourceValue(t, raw[a.api], a.def)
		}
		obj, d := types.ObjectValue(ref.types, vals)
		diags.Append(d...)
		*ref.obj = obj
	}
}

func sourceValue(t attr.Type, v any, def string) attr.Value {
	switch t {
	case types.StringType:
		s, _ := v.(string)
		if s == "" {
			if def != "" {
				return types.StringValue(def)
			}
			return types.StringNull()
		}
		return types.StringValue(s)
	case types.Int64Type:
		if n, ok := v.(float64); ok {
			return types.Int64Value(int64(n))
		}
		return types.Int64Null()
	case types.BoolType:
		if b, ok := v.(bool); ok {
			return types.BoolValue(b)
		}
		return types.BoolNull()
	}
	items, _ := v.([]any)
	if len(items) == 0 {
		return types.ListNull(types.StringType)
	}
	elems := make([]attr.Value, 0, len(items))
	for _, it := range items {
		s, _ := it.(string)
		elems = append(elems, types.StringValue(s))
	}
	return types.ListValueMust(types.StringType, elems)
}

func toRawMap(v any, diags *diag.Diagnostics) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		diags.AddError("Error decoding service", err.Error())
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		diags.AddError("Error decoding service", err.Error())
	}
	return out
}

// seedDeployStatus is last_deployment_status for a service Terraform did
// not deploy (import, deploy_on_change = false): Dokploy's own status, where
// only error is kept and anything else (running, idle) reads as done.
func seedDeployStatus(serviceStatus string) types.String {
	if serviceStatus == hooks.DeployStatusError {
		return types.StringValue(hooks.DeployStatusError)
	}
	return types.StringValue(hooks.DeployStatusDone)
}

// reconcileDeployStatus replaces a status Terraform could not confirm
// (unset after import, timeout, error) with the outcome of the service's
// latest finished deployment, so a deploy that kept running after a timeout,
// or one fixed from the UI, is picked up on refresh.
func reconcileDeployStatus(current types.String, serviceStatus string, raw map[string]any) types.String {
	if current.ValueString() == hooks.DeployStatusDone {
		return current
	}
	items, _ := raw["deployments"].([]any)
	type dep struct {
		at     time.Time
		status string
	}
	var deps []dep
	for _, it := range items {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		if p, _ := m["isPreviewDeployment"].(bool); p {
			continue
		}
		s, _ := m["status"].(string)
		at, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(m["createdAt"]))
		deps = append(deps, dep{at, s})
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].at.After(deps[j].at) })
	if len(deps) > 0 {
		switch deps[0].status {
		case hooks.DeployStatusDone, hooks.DeployStatusError, hooks.DeployStatusCancelled:
			return types.StringValue(deps[0].status)
		}
	}
	if current.IsNull() {
		return seedDeployStatus(serviceStatus)
	}
	return current
}

// saveEnv calls <service>.saveEnvironment with every env-like field it takes.
func saveEnv(ctx context.Context, hc *HookContext, procedure string, body map[string]any, maps map[string]types.Map) diag.Diagnostics {
	var diags diag.Diagnostics
	for key, m := range maps {
		if !known(m) {
			body[key] = nil
			continue
		}
		s := envToAPI(ctx, m, &diags)
		body[key] = s.ValueString()
	}
	if diags.HasError() {
		return diags
	}
	if err := hc.Client.Mutate(ctx, procedure, body, nil); err != nil {
		diags.AddError("Error saving environment variables", err.Error()+"\n\nsaveEnvironment needs the envVars:write permission on the service.")
	}
	return diags
}
