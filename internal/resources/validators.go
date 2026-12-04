package resources

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// envMapValidator rejects keys and values that do not survive Dokploy's
// dotenv parser and warns about shell-style ${VAR} references.
type envMapValidator struct{}

func (envMapValidator) Description(context.Context) string {
	return "keys and values must be representable in a dotenv file"
}

func (v envMapValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (envMapValidator) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for key, raw := range req.ConfigValue.Elements() {
		p := req.Path.AtMapKey(key)
		if err := hooks.ValidateEnvKey(key); err != nil {
			resp.Diagnostics.AddAttributeError(p, "Invalid environment variable name", err.Error())
			continue
		}
		s, ok := raw.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		if err := hooks.ValidateEnvValue(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(p, "Invalid environment variable value", fmt.Sprintf("%s: %s", key, err))
		}
		if hooks.UnescapedInterpolation(s.ValueString()) {
			resp.Diagnostics.AddAttributeWarning(p, "Shell-style reference is not expanded by Dokploy",
				fmt.Sprintf("%s contains \"${\" without a second brace. Dokploy only expands ${{project.NAME}}, ${{environment.NAME}} and ${{NAME}}, written $${{project.NAME}} in HCL; anything else is passed to the container verbatim.", key))
		}
	}
}

// appNamePrefixRequiresReplace replaces only when the configured prefix is
// not the one app_name was built from, so imports and derived values never
// plan a replacement.
func appNamePrefixRequiresReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			if req.ConfigValue.IsNull() || req.StateValue.IsNull() {
				return
			}
			// An unknown prefix may differ once known, and the plan cannot add
			// a replacement at apply time.
			if req.ConfigValue.IsUnknown() {
				resp.RequiresReplace = true
				return
			}
			var appName types.String
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("app_name"), &appName)...)
			if known(appName) {
				resp.RequiresReplace = !hooks.AppNameHasPrefix(appName.ValueString(), req.ConfigValue.ValueString())
				return
			}
			resp.RequiresReplace = !req.ConfigValue.Equal(req.StateValue)
		},
		"Replaces the resource when app_name was not built from the configured prefix.",
		"Replaces the resource when `app_name` was not built from the configured prefix.",
	)
}

// Dokploy lowercases the prefix and turns spaces into dashes before adding
// the suffix, so only values that survive that unchanged are accepted, and
// the full name must fit Docker's 63 character service name limit.
func appNamePrefixValidator() validator.String {
	return stringvalidator.All(
		stringvalidator.LengthBetween(1, 63-hooks.AppNameSuffixLen),
		stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9._-]+$`), "must only contain lowercase letters, digits, dots, underscores and hyphens"),
	)
}
