package observability

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

// declaredEnums reads every typed string constant from enums.go, so adding a
// constant without updating the schemas fails the lockstep test.
func declaredEnums(t *testing.T) map[string][]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "enums.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	enums := map[string][]string{"ProviderType": config.SupportedProviderTypes()}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			id, ok := vs.Type.(*ast.Ident)
			if !ok {
				t.Fatalf("enum constant %s must declare its type", vs.Names[0].Name)
			}
			v, err := strconv.Unquote(vs.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			enums[id.Name] = append(enums[id.Name], v)
		}
	}
	for _, v := range enums {
		slices.Sort(v)
	}
	return enums
}

type lockstep struct {
	t       *testing.T
	defs    map[string]any
	enums   map[string][]string
	visited map[string]bool
}

func (l *lockstep) node(path string, ty reflect.Type, n map[string]any) {
	l.t.Helper()
	if ty.Kind() == reflect.Pointer {
		ty = ty.Elem()
	}
	named := ty.Kind() == reflect.String && ty.Name() != "string"
	if named || (ty.Kind() == reflect.Struct && ty != reflect.TypeOf(time.Time{})) {
		if want := "#/$defs/" + ty.Name(); n["$ref"] != want {
			l.t.Errorf("%s: $ref = %v, want %s", path, n["$ref"], want)
			return
		}
		l.def(ty)
		return
	}
	want := ""
	switch ty.Kind() {
	case reflect.Struct, reflect.String:
		want = "string"
		if ty.Kind() == reflect.Struct && n["format"] != "date-time" {
			l.t.Errorf("%s: time.Time needs format date-time", path)
		}
	case reflect.Bool:
		want = "boolean"
	case reflect.Int, reflect.Int64:
		want = "integer"
	case reflect.Float64:
		want = "number"
	case reflect.Slice:
		want = "array"
		items, _ := n["items"].(map[string]any)
		l.node(path+"[]", ty.Elem(), items)
	case reflect.Map:
		want = "object"
		vals, _ := n["additionalProperties"].(map[string]any)
		l.node(path+"{}", ty.Elem(), vals)
	default:
		l.t.Fatalf("%s: unsupported Go kind %s", path, ty.Kind())
	}
	if n["type"] != want {
		l.t.Errorf("%s: type = %v, want %s", path, n["type"], want)
	}
}

func (l *lockstep) def(ty reflect.Type) {
	l.t.Helper()
	name := ty.Name()
	if l.visited[name] {
		return
	}
	l.visited[name] = true
	d, ok := l.defs[name].(map[string]any)
	if !ok {
		l.t.Errorf("schema is missing $defs/%s", name)
		return
	}
	if ty.Kind() == reflect.String {
		var got []string
		raw, _ := d["enum"].([]any)
		for _, v := range raw {
			got = append(got, v.(string))
		}
		slices.Sort(got)
		if !reflect.DeepEqual(got, l.enums[name]) {
			l.t.Errorf("enum drift for %s: schema=%v Go=%v", name, got, l.enums[name])
		}
		return
	}
	if d["additionalProperties"] != false {
		l.t.Errorf("%s: additionalProperties must be false", name)
	}
	props, _ := d["properties"].(map[string]any)
	var required []string
	raw, _ := d["required"].([]any)
	for _, v := range raw {
		required = append(required, v.(string))
	}
	seen := map[string]bool{}
	var wantRequired []string
	var walk func(reflect.Type)
	walk = func(st reflect.Type) {
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if key == "" {
				l.t.Errorf("%s.%s has no json tag", name, f.Name)
				continue
			}
			if y, ok := f.Tag.Lookup("yaml"); ok && y != f.Tag.Get("json") {
				l.t.Errorf("%s.%s yaml tag %q differs from json tag", name, f.Name, y)
			}
			omit := strings.Contains(opts, "omitempty")
			kind := f.Type.Kind()
			if (kind == reflect.Slice || kind == reflect.Map) && !omit && name+"."+f.Name != "DashboardRegistry.Repos" {
				l.t.Errorf("%s.%s must be omitempty so it never encodes as null", name, f.Name)
			}
			if !omit {
				wantRequired = append(wantRequired, key)
			}
			seen[key] = true
			n, ok := props[key].(map[string]any)
			if !ok {
				l.t.Errorf("%s: Go field %q is missing from the schema", name, key)
				continue
			}
			l.node(name+"."+key, f.Type, n)
		}
	}
	walk(ty)
	for key := range props {
		if !seen[key] {
			l.t.Errorf("%s: schema property %q has no Go field", name, key)
		}
	}
	slices.Sort(required)
	slices.Sort(wantRequired)
	if !slices.Equal(required, wantRequired) {
		l.t.Errorf("%s required drift: schema=%v Go=%v", name, required, wantRequired)
	}
}

func TestJSONSchemasMatchGoTypes(t *testing.T) {
	enums := declaredEnums(t)
	usedEnums := map[string]bool{}
	for file, roots := range map[string][]any{
		"observability-v1.schema.json":   {RepoSnapshot{}, OrgRollup{}, TimelineEntry{}, ActionAuditEntry{}},
		"run-receipt.schema.json":        {RunReceipt{}},
		"factory-status.schema.json":     {FactoryStatus{}},
		"dashboard-registry.schema.json": {DashboardRegistry{}},
	} {
		t.Run(file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", file))
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			defs, _ := doc["$defs"].(map[string]any)
			l := &lockstep{t: t, defs: defs, enums: enums, visited: map[string]bool{}}
			for _, r := range roots {
				l.def(reflect.TypeOf(r))
			}
			for name := range defs {
				if !l.visited[name] {
					t.Errorf("$defs/%s is not reachable from any Go type", name)
				}
			}
			for name := range l.visited {
				usedEnums[name] = true
			}
		})
	}
	for name := range enums {
		if !usedEnums[name] {
			t.Errorf("enum %s appears in no schema", name)
		}
	}
}
