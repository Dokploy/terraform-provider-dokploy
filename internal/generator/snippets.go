package generator

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func (a *attr) GoType() string {
	switch a.TFType {
	case "string":
		return "types.String"
	case "bool":
		return "types.Bool"
	case "int64":
		return "types.Int64"
	case "float64":
		return "types.Float64"
	case "string_list":
		return "types.List"
	default:
		return "types.Map"
	}
}

var typePkg = map[string]string{"string": "string", "bool": "bool", "int64": "int64", "float64": "float64", "env_map": "map", "string_map": "map", "string_list": "list"}

var schemaKind = map[string]string{"string": "StringAttribute", "bool": "BoolAttribute", "int64": "Int64Attribute", "float64": "Float64Attribute", "env_map": "MapAttribute", "string_map": "MapAttribute", "string_list": "ListAttribute"}

func goLiteral(tfType string, v any) (string, error) {
	switch tfType {
	case "string":
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("default %v is not a string", v)
		}
		return strconv.Quote(s), nil
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return "", fmt.Errorf("default %v is not a bool", v)
		}
		return strconv.FormatBool(b), nil
	case "int64":
		i, ok := v.(int)
		if !ok {
			return "", fmt.Errorf("default %v is not an integer", v)
		}
		return strconv.Itoa(i), nil
	case "float64":
		switch n := v.(type) {
		case int:
			return strconv.Itoa(n) + ".0", nil
		case float64:
			return strconv.FormatFloat(n, 'g', -1, 64), nil
		}
	}
	return "", fmt.Errorf("defaults are not supported for %s attributes", tfType)
}

func quoteList(vals []string) string {
	q := make([]string, len(vals))
	for i, v := range vals {
		q[i] = strconv.Quote(v)
	}
	return strings.Join(q, ", ")
}

// schemaExpr renders the resource schema attribute.
func (a *attr) schemaExpr(pkg string, dataSource bool) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s{\n", pkg, schemaKind[a.TFType])
	if a.TFType == "env_map" || a.TFType == "string_map" || a.TFType == "string_list" {
		b.WriteString("ElementType: types.StringType,\n")
	}
	if a.Description != "" {
		fmt.Fprintf(&b, "MarkdownDescription: %s,\n", strconv.Quote(a.Description))
	}
	flag := func(name string, on bool) {
		if on {
			fmt.Fprintf(&b, "%s: true,\n", name)
		}
	}
	flag("Required", a.Required)
	flag("Optional", a.Optional)
	flag("Computed", a.Computed)
	flag("Sensitive", a.Sensitive)
	flag("WriteOnly", a.WriteOnly)
	if dataSource {
		b.WriteString("}")
		return b.String(), nil
	}
	tp := typePkg[a.TFType]
	if a.Default != nil {
		lit, err := goLiteral(a.TFType, a.Default)
		if err != nil {
			return "", fmt.Errorf("%s: %w", a.TFName, err)
		}
		fn := map[string]string{"string": "StaticString", "bool": "StaticBool", "int64": "StaticInt64", "float64": "StaticFloat64"}[a.TFType]
		fmt.Fprintf(&b, "Default: %sdefault.%s(%s),\n", tp, fn, lit)
	}
	var mods []string
	if a.Replace {
		mods = append(mods, tp+"planmodifier.RequiresReplace()")
	}
	if d, ok := deriveFuncs[a.DeriveOnRead]; ok && a.Optional {
		mods = append(mods, d.modifier)
	}
	if a.Stable && a.Computed && a.Default == nil {
		mods = append(mods, tp+"planmodifier.UseStateForUnknown()")
	}
	if len(mods) > 0 {
		fmt.Fprintf(&b, "PlanModifiers: []planmodifier.%s{%s},\n", upperFirst(strings.Replace(tp, "int64", "Int64", 1)), strings.Join(mods, ", "))
	}
	var vals []string
	if len(a.Enum) > 0 && (a.Optional || a.Required) {
		vals = append(vals, "stringvalidator.OneOf("+quoteList(a.Enum)+")")
	}
	if len(a.NotOneOf) > 0 && (a.Optional || a.Required) {
		vals = append(vals, "stringvalidator.NoneOf("+quoteList(a.NotOneOf)+")")
	}
	if d, ok := deriveFuncs[a.DeriveOnRead]; ok && a.Optional {
		vals = append(vals, d.validator)
	}
	if a.WriteOnly {
		vals = append(vals, fmt.Sprintf("%svalidator.ConflictsWith(path.MatchRoot(%q))", tp, a.WOBase.TFName))
	}
	if a.ValidateEnv {
		vals = append(vals, "envMapValidator{}")
	}
	if len(vals) > 0 {
		if (len(a.Enum) > 0 || len(a.NotOneOf) > 0) && a.TFType != "string" {
			return "", fmt.Errorf("%s: enum validation is only supported on strings", a.TFName)
		}
		fmt.Fprintf(&b, "Validators: []validator.%s{%s},\n", upperFirst(strings.Replace(tp, "int64", "Int64", 1)), strings.Join(vals, ", "))
	}
	b.WriteString("}")
	return b.String(), nil
}

// readExpr is the Go expression that turns field r.<F> of the typed read
// response into the attribute's Terraform value.
// m is the model being filled; it still holds the prior value, which
// derived and clearable attributes compare against.
func (a *attr) readExpr() string {
	f := a.ReadField
	ref := "r." + f.Name
	prior := "m." + a.GoName
	str := "string(" + ref + ")"
	if f.Pointer {
		str = "derefString(" + ref + ")"
	}
	if a.DeriveOnRead != "" {
		return fmt.Sprintf(deriveFuncs[a.DeriveOnRead].read, prior, str)
	}
	var expr string
	if a.TFType == "env_map" {
		expr = fmt.Sprintf("envFromAPI(%s, diags, %q)", str, a.TFName)
	} else {
		fn := map[string]string{"string": "tfString", "bool": "tfBool", "int64": "tfInt64", "float64": "tfFloat64", "string_list": "tfStringList"}[a.TFType]
		if f.Pointer {
			fn += "Ptr"
		}
		expr = fn + "(" + ref + ")"
	}
	switch a.TFType {
	case "string", "env_map", "string_list":
		if a.Clearable {
			return fmt.Sprintf("emptyAsNull(%s, %s)", expr, prior)
		}
	}
	return expr
}

// apiExpr is the attribute value as it goes into a request (env maps are
// serialized to a types.String first).
func (a *attr) apiExpr(model string) string {
	if a.TFType == "env_map" {
		return fmt.Sprintf("envToAPI(ctx, %s.%s, &resp.Diagnostics)", model, a.GoName)
	}
	return model + "." + a.GoName
}

func (a *attr) nullValue() string {
	switch a.TFType {
	case "string":
		return "types.StringNull()"
	case "bool":
		return "types.BoolNull()"
	case "int64":
		return "types.Int64Null()"
	case "float64":
		return "types.Float64Null()"
	case "string_list":
		return "types.ListNull(types.StringType)"
	default:
		return "types.MapNull(types.StringType)"
	}
}

func (a *attr) defaultValue() string {
	lit, _ := goLiteral(a.TFType, a.Default)
	switch a.TFType {
	case "string":
		return "types.StringValue(" + lit + ")"
	case "bool":
		return "types.BoolValue(" + lit + ")"
	case "int64":
		return "types.Int64Value(" + lit + ")"
	default:
		return "types.Float64Value(" + lit + ")"
	}
}

func (a *attr) createDefaultLiteral() string {
	lit, err := goLiteral(a.TFType, a.CreateDefault)
	if err != nil {
		return strconv.Quote(fmt.Sprint(a.CreateDefault))
	}
	return lit
}

func sortedImports(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (a *attr) HasDefault() bool       { return a.Default != nil }
func (a *attr) HasCreateDefault() bool { return a.CreateDefault != nil }
