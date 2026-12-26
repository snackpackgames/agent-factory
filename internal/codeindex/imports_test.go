package codeindex

import (
	"reflect"
	"testing"
)

func TestImportsAcrossLanguages(t *testing.T) {
	cases := []struct {
		path, src string
		want      []string
	}{
		{"a/x.go", "package a\nimport (\n\t\"fmt\"\n\tdb \"m.io/app/infra\"\n)\nfunc broken( {", []string{"fmt", "m.io/app/infra"}},
		{"app/domain/x.py", "from ..infra import db as d, cache\nimport os, app.infra.sql\n", []string{"app/infra", "app/infra/db", "app/infra/cache", "os", "app/infra/sql"}},
		{"src/domain/x.ts", "import { a } from '../infra/db'\nconst b = require(\"lodash\")\nawait import('./c')\n", []string{"src/infra/db", "lodash", "src/domain/c"}},
		{"X.cs", "using App.Infra;\nusing static App.Util.Math;\n", []string{"App/Infra", "App/Util/Math"}},
		{"x.rs", "pub use crate::infra::db;\n", []string{"crate/infra/db"}},
		{"src/x.c", "#include <stdio.h>\n#include \"../infra/db.h\"\n", []string{"stdio.h", "infra/db.h"}},
		{"x.gd", "const A = preload(\"res://infra/db.gd\")\n", []string{"infra/db.gd"}},
	}
	for _, c := range cases {
		if got := Imports(c.path, c.src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.path, got, c.want)
		}
	}
}
