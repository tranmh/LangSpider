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
	// Definitions lists the types and functions of the file in source order, an
	// enclosing definition before those inside it.
	Definitions []Definition
	Calls       []Call
	Variables   []Variable
	// Exports are the names under which a JavaScript or TypeScript module
	// offers what it declares, "default" and "module.exports" included. Exports
	// that name another module are imports of the kind ImportReexport.
	Exports []Binding
	// Macros are the function-like macros a C or C++ file defines: what looks
	// like a call of one is not a call.
	Macros []string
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
	DefRecord      DefinitionKind = "record"   // C#
	DefDelegate    DefinitionKind = "delegate" // C#
	DefNamed       DefinitionKind = "type"     // type A B in Go, B being neither struct nor interface

	// DefAlias is another name for Definition.Type, and DefObject an object
	// literal bound to a name, whose functions are its methods (JavaScript and
	// TypeScript). They only help to resolve calls and are not in the graph.
	DefAlias  DefinitionKind = "alias"
	DefObject DefinitionKind = "object"
)

// IsFunction reports whether definitions of this kind can be called and have
// calls in them.
func (k DefinitionKind) IsFunction() bool {
	return k == DefFunction || k == DefMethod || k == DefConstructor
}

// Definition is a function, method or type defined in the file.
//
// Named functions are definitions wherever they are, also inside of others, and
// so are functions bound to a name: const f = () => {} in JavaScript, in Go
// only at package level. Calls in other anonymous functions belong to the
// definition around them. A property with code in its accessors is a method, see
// Accessor.
type Definition struct {
	Kind DefinitionKind
	Name string
	// QualifiedName is the name within the namespace or module: "Server.Start",
	// "outer.inner"; with "::" in C++. A C++ destructor is called ~T.
	QualifiedName string
	// Namespace is the full enclosing namespace in C#, PHP and C++, where a file
	// may have several.
	Namespace string
	// Owner is the qualified name of the enclosing or receiver type, if any. In
	// Go and C++ that type may be defined in another file.
	Owner     string
	Arity     int // number of type parameters of a C# type: List and List<T> are different types
	StartLine int // 1-based
	StartCol  int // 1-based, in bytes; with StartLine part of the Function id
	EndLine   int

	Parent int // index of the enclosing definition, -1 for none

	// MinArgs and MaxArgs bound the number of arguments, without a receiver.
	// MaxArgs is -1 if there is no upper bound.
	MinArgs, MaxArgs int
	// Type is what a function returns, a tuple for several results in Go, and
	// what an alias or a Go type stands for.
	Type *Type
	// Result is the first returned expression, where functions often have no
	// declared type: JavaScript, TypeScript and Python.
	Result *Expr
	Bases  []Base // of a type

	// Declared marks functions without a body: prototypes in C and C++, methods
	// of interfaces, and abstract methods. They tell what a call means, but the
	// graph has the implementations only.
	Declared  bool
	Static    bool // in C: only visible in this file
	Accessor  bool // a property or an operator: its code is run, but not by a call of its name
	Extension bool // C# extension method; the extended value is not counted as an argument
	// Signature is a normalised list of parameter and result types, in Go,
	// where it tells which types implement an interface.
	Signature string
}

// Base is a type that a type extends, implements or, in Go, embeds.
type Base struct {
	Type *Type
	// Implements is set where the syntax tells interfaces from classes.
	Implements bool
}

// Variable is a variable, parameter or field.
type Variable struct {
	Name string
	// Scope is the index of the definition it belongs to: a type for a field, a
	// function, or -1 for the file.
	Scope int
	// Line and EndLine are where it can be used, other than for fields.
	Line, EndLine int
	Type          *Type // declared type, or nil
	Init          *Expr // what it is initialised with, if there is no type
	Receiver      bool  // of the method: this, self, or the receiver in Go
}

// Type is a type as written, without what does not matter for finding methods:
// pointers, references, qualifiers, nullability.
//
//	[]T, T[]        {Name: "[]", Args: T}
//	map[K]V         {Name: "map", Args: K, V}
//	(A, B) in Go    {Name: "()", Args: A, B}
//	A<B, C>         {Name: "A", Args: B, C}
type Type struct {
	Name string // possibly qualified, in the syntax of the language: "a.B", "a::B", `A\B`
	Args []*Type
}

type ExprKind int

const (
	ExprName    ExprKind = iota // Name: a variable, function, type, package, ...
	ExprMember                  // X.Name
	ExprCall                    // X(...); N selects one of several results
	ExprIndex                   // X[...], also an element of X in a loop
	ExprAwait                   // await X
	ExprThis                    // this, self, $this
	ExprSuper                   // super, base, parent
	ExprType                    // Type itself, as in T::f()
	ExprValue                   // a value of the known Type: new T(), T{}, a cast
	ExprLiteral                 // a string, number, array, function, ...
)

// Expr is what matters of an expression to find out its type. A nil Expr stands
// for everything else.
type Expr struct {
	Kind ExprKind
	Name string
	X    *Expr
	Type *Type
	N    int
}

// Call is one call site.
type Call struct {
	Name     string // called name, e.g. "Println"; for New the type name as written
	Receiver *Expr  // expression before the name, e.g. fmt or this; nil if there is none
	// Dynamic marks a receiver too complex for Expr.
	Dynamic bool
	// New means that the call runs a constructor: of Type, or without a Type of
	// the class or base class that Receiver stands for, as in super().
	New  bool
	Type *Type
	// Tentative marks what may not be a call: in C++, m(x) in a constructor's
	// initialisers calls something only if m is a class.
	Tentative bool
	Args      int // number of arguments, -1 if unknown
	Line      int // 1-based, of the name
	Caller    int // index into FileFacts.Definitions, -1 for top-level code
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
