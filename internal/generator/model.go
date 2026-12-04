package generator

import (
	"fmt"
	"sort"
	"strings"
)

// attr is one Terraform attribute after merging OpenAPI and the manifest.
type attr struct {
	APIName     string
	TFName      string
	GoName      string
	TFType      string
	Description string

	Required, Optional, Computed bool
	Sensitive, WriteOnly         bool
	Stable                       bool
	Replace                      bool
	Default                      any
	Enum, NotOneOf               []string
	ValidateEnv                  bool

	InCreate      bool
	CreateKey     string
	CreateDefault any
	InUpdate      bool
	UpdateOnly    bool
	Nullable      bool
	Clearable     bool

	ReadField    *goField
	DeriveOnRead string
	NoReadback   bool

	Extra        bool
	IsMove       bool
	Redeploy     bool
	InDataSource bool
	// WOBase is set on <x>_wo and <x>_wo_version: the attribute they feed.
	WOBase    *attr
	WOVersion *attr
	WO        *attr
}

// block is a single nested block of provider-only attributes.
type block struct {
	TFName, GoName, Description string
	Redeploy                    bool
	Attrs                       []*attr
	Required                    []string
}

type deleteParam struct {
	APIName string
	Attr    *attr
}

type resourceModel struct {
	M            *Manifest
	TypeName     string // dokploy_<name>
	Lower        string // project, sshKey
	Camel        string // Project, SSHKey
	ReadType     string
	ReadMethod   string
	ReadParam    string
	UpdateKeys   []string
	Attrs        []*attr
	Blocks       []*block
	DSAttrs      []*attr
	DeleteParams []deleteParam
	Notes        []string
	Singleton    bool

	readFields map[string]goField
}

func (rm *resourceModel) attr(tfName string) *attr {
	for _, a := range rm.Attrs {
		if a.TFName == tfName {
			return a
		}
	}
	return nil
}

func buildModel(m *Manifest, spec *Spec, gt *goTypes) (*resourceModel, error) {
	rm := &resourceModel{M: m, TypeName: "dokploy_" + m.Name, Lower: lowerCamel(m.Name), Camel: goName(m.Name)}

	readProc, err := spec.procedure(m.Operations.Read.Procedure)
	if err != nil {
		return nil, err
	}
	rm.ReadMethod = readProc.method
	rm.ReadType = OutputTypeName(readProc.name)
	if !gt.has(rm.ReadType) {
		return nil, fmt.Errorf("%s: %s has no typed output yet; it needs .output() in Dokploy before this manifest can be generated", m.file, readProc.name)
	}
	readFields := gt.structs[rm.ReadType]
	rm.readFields = readFields
	if readFields == nil {
		return nil, fmt.Errorf("%s: %s is not an object type", m.file, rm.ReadType)
	}
	params := readProc.queryParams()
	switch len(params) {
	case 0:
		rm.Singleton = true
	case 1:
		rm.ReadParam = params[0]
	default:
		return nil, fmt.Errorf("%s: read procedure %s takes %d parameters; only one id parameter is supported", m.file, readProc.name, len(params))
	}
	readSchemaFields := objectFields(readProc.output())

	var createIn, updateIn map[string]field
	if m.Operations.Create != nil {
		p, err := spec.procedure(m.Operations.Create.Procedure)
		if err != nil {
			return nil, err
		}
		createIn = p.inputs()
	}
	if m.Operations.Update != nil {
		p, err := spec.procedure(m.Operations.Update.Procedure)
		if err != nil {
			return nil, err
		}
		updateIn = p.inputs()
		for k := range updateIn {
			if k != m.IDField {
				rm.UpdateKeys = append(rm.UpdateKeys, k)
			}
		}
		sort.Strings(rm.UpdateKeys)
	}
	for _, op := range []*MoveOp{m.Operations.Move} {
		if op == nil {
			continue
		}
		if _, err := spec.procedure(op.Procedure); err != nil {
			return nil, err
		}
		if op.TargetParam == "" {
			op.TargetParam = "targetEnvironmentId"
		}
	}
	if m.Operations.Delete != nil {
		if _, err := spec.procedure(m.Operations.Delete.Procedure); err != nil {
			return nil, err
		}
	}

	names := map[string]bool{}
	for k := range createIn {
		names[k] = true
	}
	for k := range updateIn {
		names[k] = true
	}
	for k := range readFields {
		names[k] = true
	}
	for k, a := range m.Attributes {
		if a.Source != "" {
			names[k] = true
		}
		if !names[k] {
			return nil, fmt.Errorf("%s: attribute %s is not an input or output of the operations; was it removed upstream?", m.file, k)
		}
	}
	delete(names, m.IDField)

	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	for _, api := range sorted {
		ov := m.Attributes[api]
		if ov == nil {
			ov = &Attribute{}
		}
		if ov.Exclude {
			continue
		}
		a, skip, err := rm.buildAttr(api, ov, createIn, updateIn, readFields, readSchemaFields)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.file, err)
		}
		if skip != "" {
			rm.Notes = append(rm.Notes, skip)
			continue
		}
		rm.Attrs = append(rm.Attrs, a)
		if ov.WriteOnly {
			rm.addWriteOnly(a)
		}
	}

	if m.Deploy != nil {
		rm.addDeployExtras()
	}
	extraNames := make([]string, 0, len(m.Extra))
	for k := range m.Extra {
		extraNames = append(extraNames, k)
	}
	sort.Strings(extraNames)
	for _, k := range extraNames {
		if rm.attr(k) != nil {
			return nil, fmt.Errorf("%s: extra attribute %s collides with a generated attribute", m.file, k)
		}
		e := m.Extra[k]
		a := &attr{
			TFName: k, GoName: goName(k), TFType: e.Type, Description: e.Description, Extra: true,
			Required: e.Required, Optional: e.Optional || e.Default != nil, Computed: e.Computed || e.Default != nil,
			Stable: e.Stable, Sensitive: e.Sensitive, Default: e.Default, InDataSource: e.DataSource,
			Redeploy: e.Redeploy, ValidateEnv: e.ValidateEnv || e.Type == "env_map", Replace: e.ReplaceOnSet,
		}
		if !a.Required && !a.Optional && !a.Computed {
			a.Optional = true
		}
		rm.Attrs = append(rm.Attrs, a)
	}

	if m.Operations.Move != nil {
		mv := rm.attrByAPI(m.Operations.Move.Attribute)
		if mv == nil {
			return nil, fmt.Errorf("%s: move attribute %s is not an attribute", m.file, m.Operations.Move.Attribute)
		}
		mv.IsMove = true
		mv.Replace = false
		mv.InUpdate = false
	}
	if err := rm.buildBlocks(); err != nil {
		return nil, fmt.Errorf("%s: %w", m.file, err)
	}
	rm.markRedeploy()
	if d := m.Operations.Delete; d != nil {
		keys := make([]string, 0, len(d.Params))
		for k := range d.Params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			a := rm.attr(d.Params[k])
			if a == nil {
				return nil, fmt.Errorf("%s: operations.delete.params.%s refers to unknown attribute %s", m.file, k, d.Params[k])
			}
			rm.DeleteParams = append(rm.DeleteParams, deleteParam{APIName: k, Attr: a})
		}
	}

	if m.HasResource() && !m.Operations.Create.FollowUpUpdate {
		for _, a := range rm.Attrs {
			if a.UpdateOnly {
				return nil, fmt.Errorf("%s: %s is only accepted by %s; set operations.create.follow_up_update: true (or exclude it)", m.file, a.APIName, m.Operations.Update.Procedure)
			}
		}
	}

	if m.DataSource != nil {
		if err := rm.buildDataSource(); err != nil {
			return nil, fmt.Errorf("%s: %w", m.file, err)
		}
	}
	return rm, nil
}

func (rm *resourceModel) attrByAPI(api string) *attr {
	for _, a := range rm.Attrs {
		if a.APIName == api && !a.Extra {
			return a
		}
	}
	return nil
}

func (rm *resourceModel) buildAttr(api string, ov *Attribute, createIn, updateIn map[string]field, readFields map[string]goField, readSchema map[string]field) (*attr, string, error) {
	a := &attr{APIName: api, Description: ov.Description, Sensitive: ov.Sensitive, Stable: ov.Stable,
		Replace: ov.Replace, Default: ov.Default,
		CreateDefault: ov.CreateDefault, NoReadback: ov.NoReadback, NotOneOf: ov.NotOneOf, DeriveOnRead: ov.DeriveOnRead}
	a.TFName = ov.Rename
	if a.TFName == "" {
		a.TFName = snake(api)
	}
	a.GoName = goName(a.TFName)

	createKey := api
	if ov.Source != "" {
		createKey = strings.TrimPrefix(ov.Source, "create.")
	}
	cf, inCreate := createIn[createKey]
	uf, inUpdate := updateIn[api]
	if ov.Source != "" {
		inUpdate = false
	}
	readKey := api
	if ov.Source != "" {
		readKey = createKey
	}
	rf, inRead := readFields[readKey]
	if ov.Source != "" && ov.DeriveOnRead == "" {
		inRead = false
	}
	if ov.NoReadback {
		inRead = false
	}

	var schemaField field
	switch {
	case inCreate:
		schemaField = cf
	case inUpdate:
		schemaField = uf
	default:
		schemaField = readSchema[readKey]
	}
	jsonKind := scalarType(schemaField.schema)
	a.TFType = ov.Type
	if a.TFType == "" {
		switch jsonKind {
		case "string":
			a.TFType = "string"
		case "boolean":
			a.TFType = "bool"
		case "integer":
			a.TFType = "int64"
		case "number":
			a.TFType = "float64"
		default:
			if isStringArray(schemaField.schema) {
				a.TFType = "string_list"
				break
			}
			if !inCreate && !inUpdate {
				return nil, fmt.Sprintf("%s: skipped read-only non-scalar field %s (relation)", rm.TypeName, api), nil
			}
			return nil, "", fmt.Errorf("attribute %s is an object, array or union; set exclude: true or a type override", api)
		}
	}
	if a.TFType == "env_map" {
		a.ValidateEnv = true
		if a.Description == "" {
			a.Description = "Environment variables as a map. Serialized to dotenv for Dokploy, which drops comments and ordering made in the UI. Write Dokploy references as `$${{project.NAME}}` in HCL."
		}
	}
	if a.Description == "" {
		a.Description = schemaField.schema.Description
	}
	if inCreate || inUpdate {
		a.Enum = enumValues(schemaField.schema)
		// Nullable decides what clearing sends to update, so the update
		// schema wins over the create one.
		if inUpdate {
			a.Nullable = isNullable(uf.schema)
		} else {
			a.Nullable = isNullable(cf.schema)
		}
	}

	a.InCreate = inCreate
	a.CreateKey = createKey
	a.InUpdate = inUpdate && !ov.NeverInUpdate && ov.UpdateVia != "hook"
	a.UpdateOnly = a.InUpdate && !inCreate

	if inRead {
		f := rf
		a.ReadField = &f
		if f.Kind == "" {
			if !inCreate && !inUpdate {
				return nil, fmt.Sprintf("%s: skipped read-only non-scalar field %s (relation)", rm.TypeName, api), nil
			}
			return nil, "", fmt.Errorf("attribute %s: read type is not a scalar; set exclude: true", api)
		}
		if err := checkKind(a, f); err != nil {
			return nil, "", err
		}
	}

	isInput := inCreate || inUpdate
	switch {
	case ov.Computed || !isInput:
		a.Computed = true
		if !inRead && !a.Stable && ov.DeriveOnRead == "" {
			return nil, fmt.Sprintf("%s: skipped %s: not an input and not readable", rm.TypeName, api), nil
		}
	case ov.Required != nil && *ov.Required:
		a.Required = true
	case inCreate && cf.required && ov.CreateDefault == nil && ov.Default == nil && ov.Required == nil && !ov.ServerDefault:
		a.Required = true
	case ov.Default != nil:
		a.Optional, a.Computed = true, true
	case ov.ServerDefault:
		a.Optional, a.Computed = true, true
		a.Stable = true
	default:
		a.Optional = true
		a.Clearable = true
	}
	if a.Computed && !a.Optional && !inRead && ov.DeriveOnRead == "" {
		a.Stable = true
	}
	createOnly := inCreate && !inUpdate && !ov.NeverInUpdate && ov.UpdateVia == "" && ov.Source == ""
	if createOnly {
		a.Replace = true
	}
	if ov.Source != "" && ov.DeriveOnRead != "" {
		a.Optional, a.Computed, a.Required, a.Clearable = true, true, false, false
		a.Stable = true
	}
	if a.Computed && !a.Optional {
		a.InCreate, a.InUpdate, a.UpdateOnly, a.Enum = false, false, false, nil
	}
	// Clearing a value Dokploy does not accept as null needs a decision: the
	// empty value (clearable), or keep what the server has (server_default).
	if a.Clearable && inUpdate && !a.Nullable && !a.Replace && !ov.Clearable {
		return nil, "", fmt.Errorf("attribute %s is optional but %s does not accept null; set server_default: true (keep the server's value when unset) or clearable: true (send the empty value)", api, rm.M.Operations.Update.Procedure)
	}
	if ov.Clearable {
		switch a.TFType {
		case "string", "env_map", "string_list":
		default:
			return nil, "", fmt.Errorf("attribute %s: clearable only applies to strings, env maps and lists; use server_default for %s", api, a.TFType)
		}
	}
	return a, "", nil
}

func checkKind(a *attr, f goField) error {
	want := map[string]string{"string": "string", "env_map": "string", "bool": "bool", "int64": "number", "float64": "number", "string_list": "string_list"}[a.TFType]
	if want != f.Kind {
		return fmt.Errorf("attribute %s: Terraform type %s does not match the read type (%s)", a.APIName, a.TFType, f.Kind)
	}
	return nil
}

func (rm *resourceModel) addWriteOnly(base *attr) {
	wo := &attr{TFName: base.TFName + "_wo", GoName: base.GoName + "WO", TFType: base.TFType, Optional: true,
		Sensitive: true, WriteOnly: true, WOBase: base,
		Description: fmt.Sprintf("Write-only variant of `%s` (Terraform 1.11+): never stored in state. Bump `%s_wo_version` to apply a new value.", base.TFName, base.TFName)}
	ver := &attr{TFName: base.TFName + "_wo_version", GoName: base.GoName + "WOVersion", TFType: "int64", Optional: true, WOBase: base,
		Description: fmt.Sprintf("Change this to send `%s_wo` again.", base.TFName)}
	// A doc note instead of PreferWriteOnlyAttribute: that warning fires on
	// every Pulumi run, where write-only values are not available.
	base.Description = strings.TrimSpace(base.Description + fmt.Sprintf(" On Terraform 1.11+ prefer `%s` to keep the value out of state.", wo.TFName))
	base.WO, base.WOVersion = wo, ver
	rm.Attrs = append(rm.Attrs, wo, ver)
}

func (rm *resourceModel) addDeployExtras() {
	m := rm.M
	if m.Extra == nil {
		m.Extra = map[string]*Extra{}
	}
	defaults := map[string]*Extra{
		"deploy_on_change":       {Type: "bool", Default: true, Description: "Deploy after create and after changes that affect the running service."},
		"deploy_timeout":         {Type: "string", Default: "15m", Description: "How long to wait for a deploy (Go duration). On timeout the deploy keeps running on the server."},
		"last_deployment_status": {Type: "string", Computed: true, Stable: true, Description: "Status of the last deploy started by Terraform: done, error, cancelled or timeout. When a deploy Terraform ran did not succeed, the next plan redeploys while deploy_on_change is true. After an import (or with deploy_on_change = false) it is the status Dokploy reports, and only error is kept: anything else reads as done."},
		"deploy_trigger":         {Type: "string_map", Optional: true, Redeploy: true, Description: "Arbitrary values; changing any of them redeploys (for example a commit SHA from CI)."},
	}
	for k, v := range defaults {
		if _, ok := m.Extra[k]; !ok {
			m.Extra[k] = v
		}
	}
}

func (rm *resourceModel) markRedeploy() {
	if rm.M.Deploy == nil {
		return
	}
	skip := map[string]bool{"name": true, "description": true}
	for _, n := range rm.M.Deploy.NoRedeploy {
		skip[n] = true
	}
	for _, a := range rm.Attrs {
		// Derived attributes only change in place when they catch up with the
		// server (an import), never in a way the service sees.
		if a.Extra || a.IsMove || a.WriteOnly || a.DeriveOnRead != "" {
			continue
		}
		api := a.APIName
		if a.WOBase != nil {
			api = a.WOBase.APIName
		}
		// An explicit redeploy wins, so update_via: hook inputs can opt in.
		if ov := rm.M.Attributes[api]; ov != nil && ov.Redeploy != nil {
			a.Redeploy = *ov.Redeploy
			continue
		}
		if !a.InCreate && !a.InUpdate && a.WOBase == nil {
			continue
		}
		if skip[a.TFName] || skip[a.APIName] {
			continue
		}
		a.Redeploy = true
	}
	for _, b := range rm.Blocks {
		b.Redeploy = !skip[b.TFName]
		if ov := rm.M.Blocks[b.TFName]; ov.Redeploy != nil {
			b.Redeploy = *ov.Redeploy
		}
	}
}

func (rm *resourceModel) buildBlocks() error {
	names := make([]string, 0, len(rm.M.Blocks))
	for k := range rm.M.Blocks {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		if rm.attr(name) != nil {
			return fmt.Errorf("block %s collides with an attribute", name)
		}
		spec := rm.M.Blocks[name]
		b := &block{TFName: name, GoName: goName(name), Description: strings.TrimSpace(spec.Description)}
		attrNames := make([]string, 0, len(spec.Attributes))
		for k := range spec.Attributes {
			attrNames = append(attrNames, k)
		}
		sort.Strings(attrNames)
		for _, k := range attrNames {
			ba := spec.Attributes[k]
			// Required nested attributes of a SingleNestedBlock are enforced even
			// when the block is absent, so they are Optional plus AlsoRequires.
			a := &attr{TFName: k, GoName: goName(k), TFType: ba.Type, Description: ba.Description,
				Optional: true, Computed: ba.Computed || ba.Default != nil, Sensitive: ba.Sensitive,
				Stable: ba.Stable, Default: ba.Default}
			if ba.Required {
				b.Required = append(b.Required, k)
				a.Description = strings.TrimSpace("Required. " + a.Description)
			}
			if ba.Computed && ba.Default == nil && !ba.Required && !ba.Stable {
				a.Stable = true
			}
			if _, err := a.schemaExpr("schema", false); err != nil {
				return fmt.Errorf("block %s: %w", name, err)
			}
			b.Attrs = append(b.Attrs, a)
		}
		rm.Blocks = append(rm.Blocks, b)
	}
	return nil
}

func (b *block) AttrType(a *attr) string {
	switch a.TFType {
	case "string":
		return "types.StringType"
	case "bool":
		return "types.BoolType"
	case "int64":
		return "types.Int64Type"
	case "float64":
		return "types.Float64Type"
	default:
		return "types.ListType{ElemType: types.StringType}"
	}
}

func (rm *resourceModel) buildDataSource() error {
	ds := rm.M.DataSource
	excluded := map[string]bool{}
	for _, e := range ds.Exclude {
		excluded[e] = true
	}
	lookupAttrs := map[string]bool{}
	if ds.Lookup != nil {
		for _, tf := range ds.Lookup.Params {
			lookupAttrs[tf] = true
		}
		for _, tf := range ds.Lookup.Match {
			lookupAttrs[tf] = true
		}
	}
	for _, a := range rm.Attrs {
		if excluded[a.TFName] || a.WriteOnly || a.WOBase != nil || a.NoReadback {
			continue
		}
		if a.Extra && !a.InDataSource {
			continue
		}
		if !a.Extra && a.ReadField == nil {
			continue
		}
		c := *a
		c.Required, c.Optional, c.Computed = false, lookupAttrs[a.TFName], true
		c.Default, c.Replace, c.Clearable, c.Stable, c.Enum, c.NotOneOf, c.ValidateEnv = nil, false, false, false, nil, nil, false
		rm.DSAttrs = append(rm.DSAttrs, &c)
		delete(lookupAttrs, a.TFName)
	}
	for k := range lookupAttrs {
		return fmt.Errorf("data_source.lookup refers to %s, which is not a data source attribute", k)
	}
	return nil
}

func snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 && !(s[i-1] >= 'A' && s[i-1] <= 'Z') {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var initialisms = map[string]string{"id": "ID", "url": "URL", "ssh": "SSH", "ip": "IP", "api": "API", "wo": "WO"}

func goName(snakeName string) string {
	var b strings.Builder
	for _, part := range strings.Split(snakeName, "_") {
		if part == "" {
			continue
		}
		if up, ok := initialisms[part]; ok {
			b.WriteString(up)
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

func lowerCamel(snakeName string) string {
	g := goName(snakeName)
	for i, r := range g {
		if r >= 'a' && r <= 'z' {
			if i <= 1 {
				return strings.ToLower(g[:1]) + g[1:]
			}
			return strings.ToLower(g[:i-1]) + g[i-1:]
		}
	}
	return strings.ToLower(g)
}

func (rm *resourceModel) idField() (goField, bool) {
	f, ok := rm.readFields[rm.M.IDField]
	return f, ok && f.Kind == "string"
}

func (rm *resourceModel) VerifyDelete() bool {
	return rm.M.Operations.Delete != nil && rm.M.Operations.Delete.VerifyDeleted
}

func (rm *resourceModel) DSDescription() string {
	if rm.M.DataSource != nil && rm.M.DataSource.Description != "" {
		return rm.M.DataSource.Description
	}
	return rm.M.Description
}
