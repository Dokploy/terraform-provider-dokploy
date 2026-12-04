package generator

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
)

// goField describes a struct field oapi-codegen emitted, found by JSON name.
// Reading the generated source (instead of predicting oapi-codegen's naming
// and pointer rules) keeps the two generators in step.
type goField struct {
	Name    string
	Pointer bool
	// Kind is string, bool, number, string_list, or "" for anything else.
	Kind string
}

type goTypes struct {
	structs    map[string]map[string]goField
	underlying map[string]ast.Expr
}

func parseGoTypes(src string) (*goTypes, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "zz_generated.go", src, 0)
	if err != nil {
		return nil, fmt.Errorf("parsing generated client types: %w", err)
	}
	gt := &goTypes{structs: map[string]map[string]goField{}, underlying: map[string]ast.Expr{}}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts := spec.(*ast.TypeSpec)
			gt.underlying[ts.Name.Name] = ts.Type
		}
	}
	for name, expr := range gt.underlying {
		st, ok := expr.(*ast.StructType)
		if !ok {
			continue
		}
		gt.structs[name] = gt.structFields(st)
	}
	return gt, nil
}

func (gt *goTypes) structFields(st *ast.StructType) map[string]goField {
	fields := map[string]goField{}
	for _, f := range st.Fields.List {
		if f.Tag == nil || len(f.Names) != 1 {
			continue
		}
		tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get("json")
		jsonName := strings.Split(tag, ",")[0]
		if jsonName == "" || jsonName == "-" {
			continue
		}
		gf := goField{Name: f.Names[0].Name}
		t := f.Type
		if star, ok := t.(*ast.StarExpr); ok {
			gf.Pointer = true
			t = star.X
		}
		gf.Kind = gt.kind(t, 0)
		fields[jsonName] = gf
	}
	return fields
}

func (gt *goTypes) kind(t ast.Expr, depth int) string {
	if depth > 10 {
		return ""
	}
	if arr, ok := t.(*ast.ArrayType); ok && arr.Len == nil {
		if gt.kind(arr.Elt, depth+1) == "string" {
			return "string_list"
		}
		return ""
	}
	id, ok := t.(*ast.Ident)
	if !ok {
		return ""
	}
	switch id.Name {
	case "string":
		return "string"
	case "bool":
		return "bool"
	case "int", "int32", "int64", "float32", "float64":
		return "number"
	}
	if u, ok := gt.underlying[id.Name]; ok {
		return gt.kind(u, depth+1)
	}
	return ""
}

func (gt *goTypes) has(typeName string) bool {
	_, ok := gt.underlying[typeName]
	return ok
}
