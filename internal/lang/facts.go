package lang

// FileFacts is everything extracted from one file, before any resolution.
type FileFacts struct {
	Path     string // repo-relative, forward slashes
	Language string
	LOC      int
	// Package is the declared package: the package clause in Go, the first
	// namespace in PHP, and the first that declares a type in C#. Empty otherwise.
	Package string
	Imports []Import
	// References are the uses of types by name, in the languages whose files
	// depend on each other without naming each other: C# and PHP.
	References []Reference
	// Definitions so far holds only what import resolution needs: the types in
	// C#, the types and top-level functions in PHP.
	Definitions []Definition
	Calls       []Call // not extracted yet
	// Err describes why the file could not be read or fully parsed. The other
	// facts then hold whatever was recovered.
	Err string
}

type ImportKind string

const (
	ImportStatic   ImportKind = "static"   // import declaration
	ImportDynamic  ImportKind = "dynamic"  // import("x")
	ImportRequire  ImportKind = "require"  // require("x"), import x = require("x")
	ImportReexport ImportKind = "reexport" // export ... from "x"
	ImportInclude  ImportKind = "include"  // #include in C and C++, include and require in PHP
	ImportFunction ImportKind = "function" // use function A\f in PHP
	ImportConst    ImportKind = "const"    // use const A\C in PHP

	// ImportReference is not a statement: it is the kind of the file
	// dependencies that follow from FileFacts.References.
	ImportReference ImportKind = "reference"
)

// Import is one import of one module or package.
type Import struct {
	// Raw is the specifier as written, without quotes. Includes of the form
	// <x.h> keep their brackets. For PHP includes see phpInclude.
	Raw      string
	Line     int // 1-based
	Kind     ImportKind
	TypeOnly bool // TypeScript: erased at compile time; Python: under "if TYPE_CHECKING"
	Global   bool // C# global using: applies to the whole project
	// Bindings are the names the import introduces, where the syntax gives
	// them. A plain Go import has none: its local name is the package clause
	// name of the target.
	Bindings []Binding
}

// Binding is a name introduced into the file by an import.
//
//	import d from "x"            {Name: "default", Local: "d"}
//	import * as ns from "x"      {Name: "*", Local: "ns"}
//	import {a as b} from "x"     {Name: "a", Local: "b"}
//	const x = require("x")       {Name: "*", Local: "x"}
//	export {a as b} from "x"     {Name: "a", Local: "b"}  (Local is the exported name)
//	export * from "x"            {Name: "*", Local: ""}
//	import alias "x"  (Go)       {Name: "*", Local: "alias"}; Local is "." or "_" for dot and blank imports
//	import a.b  (Python)         {Name: "*", Local: "a.b"}: the qualifier that reaches the module
//	import a.b as c              {Name: "*", Local: "c"}
//	from a.b import c as d       {Name: "c", Local: "d"}
//	from a.b import *            {Name: "*", Local: "."}
//	use A\B as C;  (PHP)         {Name: "*", Local: "C"}; Raw is the full name A\B, also in groups
//	using N;  (C#)               none: it opens the namespace N
//	using static N.T;            {Name: "*", Local: "."}
//	using A = N.T;               {Name: "*", Local: "A"}
type Binding struct {
	Name  string // name in the imported module, "*" for the whole module
	Local string // name in this file
}

type DefinitionKind string

const (
	DefFunction    DefinitionKind = "function"
	DefMethod      DefinitionKind = "method"
	DefConstructor DefinitionKind = "constructor"
	DefClass       DefinitionKind = "class"
	DefStruct      DefinitionKind = "struct"
	DefInterface   DefinitionKind = "interface"
	DefEnum        DefinitionKind = "enum"
	DefTrait       DefinitionKind = "trait"    // PHP
	DefDelegate    DefinitionKind = "delegate" // C#
)

// Definition is a function, method or type defined in the file.
type Definition struct {
	Kind          DefinitionKind
	Name          string
	QualifiedName string // within the file's package, e.g. "Server.Start"
	// Namespace is the full enclosing namespace in C# and PHP, where a file may
	// have several.
	Namespace string
	Owner     string // qualified name of the enclosing or receiver type, if any
	Arity     int    // number of type parameters of a C# type: List and List<T> are different types
	StartLine int    // 1-based
	StartCol  int    // 1-based, in bytes; with StartLine part of the Function id
	EndLine   int
}

// Call is one call site.
type Call struct {
	Name      string // called name, e.g. "Println"
	Qualifier string // expression before the name, e.g. "fmt" or "this"
	Line      int    // 1-based
	Caller    int    // index into FileFacts.Definitions, -1 for top-level code
}

// Reference is a use of a type by name.
type Reference struct {
	Name string // as written, without type arguments: "Foo", "A.B.Foo", "\\A\\Foo"
	// Scope is where the lookup starts: the enclosing namespace, in C# followed
	// by the enclosing types.
	Scope string
	Line  int // 1-based; the first use of this name in this scope
	Arity int // number of C# type arguments
	// Attribute marks [Foo] in C#, which may refer to FooAttribute.
	Attribute bool
	// Access marks a C# name before a dot in an expression, as in Foo.Bar.Baz.
	// The type can be any prefix of it, or there is none and it is a variable.
	Access bool
}
