package extract

import (
	"fmt"
	"strings"
	"testing"

	"langspider/internal/lang"
)

func importString(imp lang.Import) string {
	s := fmt.Sprintf("%s %s", imp.Kind, imp.Raw)
	if imp.TypeOnly {
		s += " type"
	}
	if imp.Global {
		s += " global"
	}
	for _, b := range imp.Bindings {
		s += " " + b.Name + ":" + b.Local
	}
	return s
}

func TestImports(t *testing.T) {
	tests := []struct{ file, src, want string }{
		{"a.py", "import a.b, c as d", "static a.b *:a.b; static c *:d"},
		{"a.py", "from a.b import (c, d as e,)", "static a.b c:c d:e"},
		{"a.py", "from . import x", "static . x:x"},
		{"a.py", "from ..a import *", "static ..a *:."},
		{"a.py", "def f():\n  try:\n    import a\n  except: pass", "static a *:a"},
		{"a.py", "if typing.TYPE_CHECKING:\n  import a\nelse:\n  import b", "static a type *:a; static b *:b"},
		{"a.py", "importlib.import_module('a')", ""},

		{"a.php", `<?php use A\B; use \A\C as D, E;`, `static A\B *:B; static A\C *:D; static E *:E`},
		{"a.php", `<?php use A\{B, C\D as E, function f};`, `static A\B *:B; static A\C\D *:E; function A\f *:f`},
		{"a.php", `<?php use function A\f; use const A\C as D;`, `function A\f *:f; const A\C *:D`},
		{"a.php", `<?php class A { use B; }`, ""},
		{"a.php", `<?php include 'a.php'; require_once("b.php");`, "include a.php; include b.php"},
		{"a.php", `<?php include __DIR__ . '/a.php'; include dirname(__FILE__) . '/b.php';`, "include __DIR__/a.php; include __DIR__/b.php"},
		{"a.php", `<?php include dirname(__DIR__, 2) . '/a.php'; include dirname(dirname(__DIR__)) . '/b.php';`,
			"include __DIR__/../../a.php; include __DIR__/../../b.php"},
		{"a.php", `<?php include ROOT . '/a.php'; include "$dir/b.php"; include "$name.php"; include $file; include "a/$b.php";`,
			"include {ROOT}/a.php; include {$dir}/b.php"},

		{"a.c", "#include <a/b.h>\n# include \"c.h\" /* x */\n#include X\n// #include \"d.h\"\n", "include <a/b.h>; include c.h"},
		{"a.cpp", "#ifdef A\n#include \"a\\b.h\"\n#else\n#include <vector>\n#endif", "include a/b.h; include <vector>"},

		{"a.cs", "using A.B; using static A.T; using X = A.B<int>.C; global using G;",
			"static A.B; static A.T *:.; static A.B.C *:X; static G global"},
		{"a.cs", "namespace N { using A; } class C { void M() { using var x = f(); using (y) {} } }", "static A"},
	}
	for _, tt := range tests {
		var got []string
		for _, imp := range extractOne(t, tt.file, tt.src).Imports {
			got = append(got, importString(imp))
		}
		if s := strings.Join(got, "; "); s != tt.want {
			t.Errorf("%s\n got  %q\n want %q", tt.src, s, tt.want)
		}
	}
}

func TestDefinitionsAndReferences(t *testing.T) {
	tests := []struct{ file, src, pkg, definitions, references string }{
		{"a.cs", `namespace A.B;
			class C<T> : D<T>, I { struct S { E.F f; } G this[H h] => new J(); K? P { get; } T t; }
			record struct R(L l); delegate M N(O[] o); enum Q { Z }`, "A.B",
			"class A.B|C`1 struct A.B|C.S struct A.B|R delegate A.B|N enum A.B|Q",
			"D`1@A.B.C I@A.B.C E.F@A.B.C.S G@A.B.C H@A.B.C J@A.B.C K@A.B.C L@A.B.R M@A.B.N O@A.B.N"},
		{"a.cs", `namespace A { namespace B { [X] class C { [Y(Z.V)] void M<U>(U u) where U : W { local.Call(); L.Call(); int local; } } } } class D {}`, "A.B",
			"class A.B|C class |D", "X@A.B.C attribute Y@A.B.C attribute Z@A.B.C access W@A.B.C L@A.B.C access"},
		{"a.cs", `class C { void M() { if (x is P p && y is not Q) { throw (R)z; } var v = typeof(S<,>); nameof(T); foreach (var i in U.All) {} } }`, "",
			"class |C", "P@C Q@C access R@C S`2@C T@C access U@C access"},
		{"a.php", `<?php namespace A; abstract class B extends C implements D, E\F { use G; function m(H|I $x, ?J $y): static { return new K(); } }
			interface L extends M {} trait N {} enum O {} function p() { function q() {} }`, "A",
			"class A|B interface A|L trait A|N enum A|O function A|p",
			`C@A D@A E\F@A G@A H@A I@A J@A K@A M@A`},
		{"a.php", `<?php namespace A { class B {} } namespace { class C { function f() { \X\Y::z; Z::$q; W::class; parent::f(); $this->g(); } } }`, "A",
			"class A|B class |C", `\X\Y@ Z@ W@`},
	}
	for _, tt := range tests {
		facts := extractOne(t, tt.file, tt.src)
		var definitions, references []string
		for _, d := range facts.Definitions {
			s := fmt.Sprintf("%s %s|%s", d.Kind, d.Namespace, d.QualifiedName)
			if d.Arity > 0 {
				s += fmt.Sprintf("`%d", d.Arity)
			}
			definitions = append(definitions, s)
		}
		for _, r := range facts.References {
			s := r.Name
			if r.Arity > 0 {
				s += fmt.Sprintf("`%d", r.Arity)
			}
			s += "@" + r.Scope
			if r.Attribute {
				s += " attribute"
			}
			if r.Access {
				s += " access"
			}
			references = append(references, s)
		}
		if facts.Package != tt.pkg {
			t.Errorf("%s\n package %q, want %q", tt.src, facts.Package, tt.pkg)
		}
		if s := strings.Join(definitions, " "); s != tt.definitions {
			t.Errorf("%s\n got  %q\n want %q", tt.src, s, tt.definitions)
		}
		if s := strings.Join(references, " "); s != tt.references {
			t.Errorf("%s\n got  %q\n want %q (err %q)", tt.src, s, tt.references, facts.Err)
		}
	}
}

func TestHeaderLanguage(t *testing.T) {
	src := map[string]string{
		"a.c": "", "b.cc": "",
		"c.h":      "#ifdef __cplusplus\nextern \"C\" {\n#endif\nint f(void); /* class of */\n",
		"macros.h": "#define X 1\n",
		"class.h":  "class Foo;\n",
		"ns.h":     "namespace a { }\n",
		"std.h":    "void f(std::string s);\n",
		"tmpl.h":   "template <class T> T f();\n",
	}
	languages := func(paths ...string) string {
		facts, err := Files(t.Context(), paths, func(p string) ([]byte, error) { return []byte(src[p]), nil }, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range facts {
			out = append(out, f.Language)
		}
		return strings.Join(out, " ")
	}
	if got := languages("a.c", "b.cc", "c.h", "macros.h", "class.h", "ns.h", "std.h", "tmpl.h"); got != "c cpp c c cpp cpp cpp cpp" {
		t.Errorf("mixed repo: %s", got)
	}
	if got := languages("b.cc", "macros.h"); got != "cpp cpp" {
		t.Errorf("C++ repo: %s", got)
	}
	if got := languages("macros.h"); got != "c" {
		t.Errorf("headers only: %s", got)
	}
}

// Facts must survive files whose root is an error node.
func TestBrokenFiles(t *testing.T) {
	for file, src := range map[string]string{
		"a.c":   "#if __has_include(<x>)\n#include <a.h>\n#endif\n)))",
		"a.php": "<?php use A; class B { function f() { $x{0} } ",
		"a.cs":  "using A; class B { void M( } }}}",
		"a.py":  "import A\ndef f(:\n",
	} {
		facts := extractOne(t, file, src)
		if facts.Err == "" || len(facts.Imports) != 1 {
			t.Errorf("%s: %+v", file, facts)
		}
	}
}
