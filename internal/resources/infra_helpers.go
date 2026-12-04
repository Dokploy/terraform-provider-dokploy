package resources

import (
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// putNullIfMissing sends an explicit null for inputs Dokploy declares
// required but nullable.
func putNullIfMissing(body map[string]any, keys ...string) {
	for _, k := range keys {
		if _, ok := body[k]; !ok {
			body[k] = nil
		}
	}
}

// dropEmpty removes keys a full-replace update filled with null or "" from
// the read, for inputs Dokploy declares non-nullable.
func dropEmpty(body map[string]any, keys ...string) {
	for _, k := range keys {
		if v, ok := body[k]; ok && (v == nil || v == "") {
			delete(body, k)
		}
	}
}

type parentRef struct {
	attr  string
	kind  string
	value types.String
}

// chooseParent enforces exactly one configured parent id and returns its
// kind. Unknown ids count as set: the parent is usually created in the same
// apply.
func chooseParent(diags *diag.Diagnostics, parents []parentRef) string {
	var set []parentRef
	for _, p := range parents {
		if !p.value.IsNull() && (p.value.IsUnknown() || p.value.ValueString() != "") {
			set = append(set, p)
		}
	}
	switch len(set) {
	case 1:
		return set[0].kind
	case 0:
		diags.AddError("Missing parent", fmt.Sprintf("Set exactly one of %s.", parentNames(parents)))
	default:
		names := make([]string, len(set))
		for i, p := range set {
			names[i] = "`" + p.attr + "`"
		}
		diags.AddAttributeError(path.Root(set[1].attr), "Conflicting parents", fmt.Sprintf("Set exactly one of %s; got %s.", parentNames(parents), strings.Join(names, ", ")))
	}
	return ""
}

func parentNames(parents []parentRef) string {
	names := make([]string, len(parents))
	for i, p := range parents {
		names[i] = "`" + p.attr + "`"
	}
	return strings.Join(names, ", ")
}

// keepInPlaceIfImported drops RequiresReplace for a no_readback attribute
// whose state is null, which only happens right after an import.
func keepInPlaceIfImported(resp *resource.ModifyPlanResponse, attr string, state types.String) {
	if !state.IsNull() {
		return
	}
	p := path.Root(attr)
	kept := resp.RequiresReplace[:0]
	for _, rp := range resp.RequiresReplace {
		if !rp.Equal(p) {
			kept = append(kept, rp)
		}
	}
	resp.RequiresReplace = kept
}

func isCloud(hc *HookContext) bool { return hc != nil && hc.Data != nil && hc.Data.IsCloud }
