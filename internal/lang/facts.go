package lang

// FileFacts is everything extracted from one file, before any resolution.
type FileFacts struct {
	Path     string // repo-relative, forward slashes
	Language string
	LOC      int
	// Package is the declared package: the package clause in Go; meant for the
	// namespace in languages that have one. Empty otherwise.
	Package     string
	Imports     []Import
	Definitions []Definition // not extracted yet
	Calls       []Call       // not extracted yet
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
)

// Import is one import of one module or package.
type Import struct {
	Raw      string // specifier as written, without quotes
	Line     int    // 1-based
	Kind     ImportKind
	TypeOnly bool // TypeScript: erased at compile time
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
)

// Definition is a function, method or type defined in the file.
type Definition struct {
	Kind          DefinitionKind
	Name          string
	QualifiedName string // within the file's package, e.g. "Server.Start"
	Owner         string // qualified name of the enclosing or receiver type, if any
	StartLine     int    // 1-based
	StartCol      int    // 1-based, in bytes; with StartLine part of the Function id
	EndLine       int
}

// Call is one call site.
type Call struct {
	Name      string // called name, e.g. "Println"
	Qualifier string // expression before the name, e.g. "fmt" or "this"
	Line      int    // 1-based
	Caller    int    // index into FileFacts.Definitions, -1 for top-level code
}
