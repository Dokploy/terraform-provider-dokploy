package generator

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oapi-codegen/oapi-codegen/v2/pkg/codegen"
)

type Spec struct {
	doc *openapi3.T
}

func LoadSpec(path string) (*Spec, error) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("loading %s: %w", path, err)
	}
	return &Spec{doc: doc}, nil
}

type procedure struct {
	name   string
	method string
	op     *openapi3.Operation
}

func (s *Spec) procedure(name string) (*procedure, error) {
	item := s.doc.Paths.Value("/" + name)
	if item == nil {
		return nil, fmt.Errorf("procedure %s not found in openapi.json", name)
	}
	if item.Post != nil {
		return &procedure{name: name, method: "POST", op: item.Post}, nil
	}
	if item.Get != nil {
		return &procedure{name: name, method: "GET", op: item.Get}, nil
	}
	return nil, fmt.Errorf("procedure %s has no GET or POST operation", name)
}

// field is one input or output property.
type field struct {
	name     string
	schema   *openapi3.Schema
	required bool
}

// inputs returns the procedure's input fields (JSON body or query params).
func (p *procedure) inputs() map[string]field {
	out := map[string]field{}
	if p.op.RequestBody != nil && p.op.RequestBody.Value != nil {
		if mt := p.op.RequestBody.Value.Content.Get("application/json"); mt != nil && mt.Schema != nil {
			return objectFields(mt.Schema.Value)
		}
	}
	for _, pr := range p.op.Parameters {
		if pr.Value == nil || pr.Value.In != "query" || pr.Value.Schema == nil {
			continue
		}
		out[pr.Value.Name] = field{name: pr.Value.Name, schema: pr.Value.Schema.Value, required: pr.Value.Required}
	}
	return out
}

func (p *procedure) queryParams() []string {
	var names []string
	for _, pr := range p.op.Parameters {
		if pr.Value != nil && pr.Value.In == "query" {
			names = append(names, pr.Value.Name)
		}
	}
	return names
}

func (p *procedure) output() *openapi3.Schema {
	r := p.op.Responses.Status(200)
	if r == nil || r.Value == nil {
		return nil
	}
	mt := r.Value.Content.Get("application/json")
	if mt == nil || mt.Schema == nil {
		return nil
	}
	return unwrapNullable(mt.Schema.Value)
}

func objectFields(s *openapi3.Schema) map[string]field {
	out := map[string]field{}
	s = unwrapNullable(s)
	if s == nil {
		return out
	}
	req := map[string]bool{}
	for _, r := range s.Required {
		req[r] = true
	}
	for name, ref := range s.Properties {
		if ref == nil || ref.Value == nil {
			continue
		}
		out[name] = field{name: name, schema: ref.Value, required: req[name]}
	}
	return out
}

// unwrapNullable turns anyOf [T, {type: null}] (possibly nested, as zod
// emits for .nullable().optional() chains) into T.
func unwrapNullable(s *openapi3.Schema) *openapi3.Schema {
	for s != nil && len(s.AnyOf) > 0 {
		var nonNull []*openapi3.Schema
		for _, ref := range s.AnyOf {
			if ref == nil || ref.Value == nil {
				continue
			}
			if isNullSchema(ref.Value) {
				continue
			}
			nonNull = append(nonNull, ref.Value)
		}
		if len(nonNull) != 1 {
			return s
		}
		s = nonNull[0]
	}
	return s
}

func isNullSchema(s *openapi3.Schema) bool {
	return s.Type != nil && len(*s.Type) == 1 && (*s.Type)[0] == "null"
}

func isNullable(s *openapi3.Schema) bool {
	if s == nil {
		return false
	}
	if s.Nullable {
		return true
	}
	if s.Type != nil && len(*s.Type) > 1 && s.Type.Includes("null") {
		return true
	}
	for _, ref := range s.AnyOf {
		if ref != nil && ref.Value != nil && (isNullSchema(ref.Value) || isNullable(ref.Value)) {
			return true
		}
	}
	return false
}

// scalarType returns the JSON scalar kind of s ("string", "boolean",
// "number", "integer") or "" for objects, arrays and unions.
func scalarType(s *openapi3.Schema) string {
	s = unwrapNullable(s)
	if s == nil || s.Type == nil {
		return ""
	}
	var kinds []string
	for _, t := range *s.Type {
		if t != "null" {
			kinds = append(kinds, t)
		}
	}
	if len(kinds) != 1 {
		return ""
	}
	switch kinds[0] {
	case "string", "boolean", "number", "integer":
		return kinds[0]
	}
	return ""
}

func isStringArray(s *openapi3.Schema) bool {
	s = unwrapNullable(s)
	if s == nil || s.Type == nil || !s.Type.Includes("array") || s.Items == nil || s.Items.Value == nil {
		return false
	}
	return scalarType(s.Items.Value) == "string"
}

func enumValues(s *openapi3.Schema) []string {
	s = unwrapNullable(s)
	if s == nil {
		return nil
	}
	var out []string
	for _, v := range s.Enum {
		if str, ok := v.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

func hasProperties(s *openapi3.Schema) bool {
	return s != nil && len(s.Properties) > 0
}

// OutputTypeName is the Go type oapi-codegen emits for a procedure's 200
// response, e.g. project.one -> ProjectOneOutput.
func OutputTypeName(proc string) string {
	var b strings.Builder
	for _, part := range strings.Split(proc, ".") {
		b.WriteString(upperFirst(part))
	}
	b.WriteString("Output")
	return b.String()
}

// GenerateClientTypes runs oapi-codegen (models only) over the 200 response
// schemas of procs, lifted into components so each gets a named type.
func GenerateClientTypes(specPath string, procs []string) (string, []string, error) {
	spec, err := LoadSpec(specPath)
	if err != nil {
		return "", nil, err
	}
	out := &openapi3.T{
		OpenAPI:    spec.doc.OpenAPI,
		Info:       spec.doc.Info,
		Paths:      openapi3.NewPaths(),
		Components: &openapi3.Components{Schemas: openapi3.Schemas{}},
	}
	var warnings []string
	sort.Strings(procs)
	for _, name := range procs {
		p, err := spec.procedure(name)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		s := p.output()
		if s == nil || isEmptyOutput(s) {
			warnings = append(warnings, fmt.Sprintf("%s has no typed output yet (needs .output() upstream); %s is not generated", name, OutputTypeName(name)))
			continue
		}
		tidySchema(s, map[*openapi3.Schema]bool{})
		out.Components.Schemas[OutputTypeName(name)] = &openapi3.SchemaRef{Value: s}
	}
	src, err := codegen.Generate(out, codegen.Configuration{
		PackageName: "client",
		Generate:    codegen.GenerateOptions{Models: true},
		Compatibility: codegen.CompatibilityOptions{
			SchemaMergingBehavior: "v3",
		},
		OutputOptions: codegen.OutputOptions{SkipPrune: true},
	})
	if err != nil {
		return "", warnings, fmt.Errorf("oapi-codegen: %w", err)
	}
	return src, warnings, nil
}

func isEmptyOutput(s *openapi3.Schema) bool {
	if s.Type != nil && s.Type.Is("object") && len(s.Properties) == 0 {
		return true
	}
	return false
}

// tidySchema drops zod's loose additionalProperties: {} so oapi-codegen emits
// plain structs instead of structs with an AdditionalProperties map and
// custom (un)marshalers; unknown fields are ignored on decode anyway.
func tidySchema(s *openapi3.Schema, seen map[*openapi3.Schema]bool) {
	if s == nil || seen[s] {
		return
	}
	seen[s] = true
	if ap := s.AdditionalProperties.Schema; ap != nil && ap.Value != nil && isEmptySchema(ap.Value) && len(s.Properties) > 0 {
		s.AdditionalProperties = openapi3.AdditionalProperties{}
	}
	for _, p := range s.Properties {
		if p != nil {
			tidySchema(p.Value, seen)
		}
	}
	if s.Items != nil {
		tidySchema(s.Items.Value, seen)
	}
	for _, list := range [][]*openapi3.SchemaRef{s.AnyOf, s.OneOf, s.AllOf} {
		for _, r := range list {
			if r != nil {
				tidySchema(r.Value, seen)
			}
		}
	}
}

func isEmptySchema(s *openapi3.Schema) bool {
	return (s.Type == nil || len(*s.Type) == 0) && len(s.Properties) == 0 && len(s.AnyOf) == 0 && len(s.OneOf) == 0 && len(s.AllOf) == 0 && s.Items == nil
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
