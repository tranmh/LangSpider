package extract

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"langspider/internal/lang"
)

func extractOne(t *testing.T, path, src string) lang.FileFacts {
	t.Helper()
	facts, err := Files(t.Context(), []string{path}, func(string) ([]byte, error) { return []byte(src), nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return facts[0]
}

func TestGoFacts(t *testing.T) {
	got := extractOne(t, "a.go", "package app\n\nimport (\n\t\"fmt\"\n\tx \"a/b\"\n\t. \"c\"\n\t_ `d`\n)")
	want := lang.FileFacts{Path: "a.go", Language: "go", LOC: 8, Package: "app", Imports: []lang.Import{
		{Raw: "fmt", Line: 4, Kind: lang.ImportStatic},
		{Raw: "a/b", Line: 5, Kind: lang.ImportStatic, Bindings: []lang.Binding{{Name: "*", Local: "x"}}},
		{Raw: "c", Line: 6, Kind: lang.ImportStatic, Bindings: []lang.Binding{{Name: "*", Local: "."}}},
		{Raw: "d", Line: 7, Kind: lang.ImportStatic, Bindings: []lang.Binding{{Name: "*", Local: "_"}}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestJSImports(t *testing.T) {
	tests := []struct {
		src  string
		want string // kind raw [type] name:local...; empty for no import
	}{
		{`import "x"`, "static x"},
		{`import d from "x"`, "static x default:d"},
		{`import d, {a, b as c} from "x"`, "static x default:d a:a b:c"},
		{`import d, * as ns from "x"`, "static x default:d *:ns"},
		{`import {default as d, "a-b" as c} from "x"`, "static x default:d a-b:c"},
		{`import type {A} from "x"`, "static x type A:A"},
		{`import {type A, type B as C} from "x"`, "static x type A:A B:C"},
		{`import {type A, b} from "x"`, "static x A:A b:b"},
		{`import d, {type A} from "x"`, "static x default:d A:A"},
		{`import {} from "x"`, "static x"},
		{`import r = require("x")`, "require x *:r"},
		{`import type T = require("x")`, "require x type *:T"},
		{`import q = NS.inner`, ""},
		{`export * from "x"`, "reexport x *:"},
		{`export * as ns from "x"`, "reexport x *:ns"},
		{`export {a, b as c} from "x"`, "reexport x a:a b:c"},
		{`export type {A} from "x"`, "reexport x type A:A"},
		{`export type * from "x"`, "reexport x type *:"},
		{`export const a = "x"`, ""},
		{`const m = require("x")`, "require x *:m"},
		{`const {a, b: c, d = 1} = require("x")`, "require x a:a b:c d:d"},
		{`const a = require("x").b`, "require x b:a"},
		{`const a = require("x")()`, "require x"},
		{`require(name)`, ""},
		{`foo.require("x")`, ""},
		{`async () => { const {a} = await import("x") }`, "dynamic x a:a"},
		{`const a = (await import("x")).default`, "dynamic x default:a"},
		{"import(`x`)", "dynamic x"},
		{"import(`x${1}`)", ""},
	}
	for _, tt := range tests {
		facts := extractOne(t, "a.ts", tt.src)
		var got []string
		for _, imp := range facts.Imports {
			s := fmt.Sprintf("%s %s", imp.Kind, imp.Raw)
			if imp.TypeOnly {
				s += " type"
			}
			for _, b := range imp.Bindings {
				s += " " + b.Name + ":" + b.Local
			}
			got = append(got, s)
		}
		if s := strings.Join(got, "; "); s != tt.want {
			t.Errorf("%s\n got  %q\n want %q (err %q)", tt.src, s, tt.want, facts.Err)
		}
	}
}

func TestErrorsStayPerFile(t *testing.T) {
	src := map[string]string{
		"bad.go":    "package a\nimport \"fmt\"\nfunc (",
		"good.js":   `import "x"`,
		"jsx.tsx":   `import "x"; const a = <b>c</b>`,
		"binary.ts": "\x00\xff\xfe\"",
		"latin1.js": "import \"caf\xe9\"",
		"empty.go":  "",
	}
	paths := []string{"bad.go", "good.js", "unreadable.go", "jsx.tsx", "binary.ts", "latin1.js", "empty.go"}
	// Enough files to keep all workers busy; run with -race to check them.
	for i := range 200 {
		p := fmt.Sprintf("f%d.ts", i)
		src[p] = fmt.Sprintf("import %q", p)
		paths = append(paths, p)
	}
	progress := 0
	facts, err := Files(t.Context(), paths, func(p string) ([]byte, error) {
		s, ok := src[p]
		if !ok {
			return nil, errors.New("no permission")
		}
		return []byte(s), nil
	}, func(done, total int) { progress++ })
	if err != nil {
		t.Fatal(err)
	}
	if progress != len(paths) {
		t.Errorf("progress called %d times, want %d", progress, len(paths))
	}
	if facts[0].Err == "" || len(facts[0].Imports) != 1 || facts[0].Package != "a" {
		t.Errorf("bad.go: want error and recovered import, got %+v", facts[0])
	}
	if facts[1].Err != "" || facts[2].Err != "no permission" || facts[3].Err != "" {
		t.Errorf("errors: %q %q %q", facts[1].Err, facts[2].Err, facts[3].Err)
	}
	if raw := facts[5].Imports[0].Raw; raw != "caf\uFFFD" {
		t.Errorf("invalid UTF-8 not replaced: %q", raw)
	}
	for i, p := range paths {
		if facts[i].Path != p {
			t.Fatalf("facts out of order at %d", i)
		}
		if i >= 7 && facts[i].Imports[0].Raw != p {
			t.Fatalf("%s has the imports of %s", p, facts[i].Imports[0].Raw)
		}
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	paths := make([]string, 1000)
	for i := range paths {
		paths[i] = "a.go"
	}
	_, err := Files(ctx, paths, func(string) ([]byte, error) { return []byte("package a"), nil }, func(done, _ int) {
		if done == 3 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
