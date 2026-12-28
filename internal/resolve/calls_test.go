package resolve_test

import (
	"fmt"
	"testing"

	"langspider/internal/resolve"
)

// callLines renders the edges of a call graph as
// "file:caller -> file:callee confidence", with the number of call sites and
// candidates if there are several.
func callLines(t *testing.T, g resolve.CallGraph) []string {
	t.Helper()
	names := map[string]string{}
	for _, f := range g.Functions {
		name := f.File.Path + ":" + resolve.FullName(f.File, f.Definition)
		if names[f.ID] != "" {
			t.Errorf("duplicate id %s", f.ID)
		}
		names[f.ID] = name
	}
	var lines []string
	for _, e := range g.Edges {
		if names[e.Caller] == "" || names[e.Callee] == "" {
			t.Errorf("edge between unknown functions: %+v", e)
		}
		s := fmt.Sprintf("%s -> %s %s", names[e.Caller], names[e.Callee], e.Confidence)
		if e.Count > 1 {
			s += fmt.Sprintf(" x%d", e.Count)
		}
		if e.Candidates > 1 {
			s += fmt.Sprintf(" of %d", e.Candidates)
		}
		lines = append(lines, s)
	}
	return lines
}

func TestCalls(t *testing.T) {
	for _, tt := range []struct {
		dir      string
		counts   resolve.CallCounts
		inherits string
		edges    string
	}{
		{"go", resolve.CallCounts{Exact: 9, Import: 5, Name: 1, External: 5, Unresolved: 1}, `store/store.go#DB implements store/store.go#Saver
store/store.go#memory implements store/store.go#Saver
store/store.go#DB extends store/store.go#base`, `
main.go:<module> -> main.go:check exact
main.go:app.run -> main.go:generic exact
main.go:app.run -> main.go:helper exact x2
main.go:app.run -> store/store.go:DB.Get import x2
main.go:app.run -> store/store.go:DB.Save name of 2
main.go:app.run -> store/store.go:Open exact
main.go:app.run -> store/store.go:base.Close import
main.go:app.run -> store/store.go:memory.Save name of 2
main.go:main -> main.go:app.run import
main.go:main -> main.go:app.stop import
main.go:main -> main.go:helper exact
main.go:main -> main.go:newApp exact
main.go:newApp -> store/store.go:Open exact
store/store.go:DB.Get -> store/store.go:DB.lookup exact`},
		{"typescript", resolve.CallCounts{Exact: 13, Import: 7, Name: 1, External: 4, Unresolved: 0}, `main.ts#Child extends lib.ts#Service`, `
lib.ts:default -> lib.ts:helper exact
lib.ts:limits.check -> lib.ts:limits.max exact
main.ts:<module> -> lib.ts:Service.constructor exact
main.ts:<module> -> main.ts:Child.constructor exact
main.ts:<module> -> main.ts:run exact
main.ts:Child.constructor -> lib.ts:Service.constructor exact
main.ts:Child.constructor -> main.ts:Child.start exact
main.ts:Child.start -> lib.ts:Service.stop exact x3
main.ts:local -> main.ts:local.inner exact
main.ts:local.inner -> main.ts:local exact
main.ts:run -> deep.ts:deep import
main.ts:run -> lib.ts:Service.onlyOne name
main.ts:run -> lib.ts:Service.stop import
main.ts:run -> lib.ts:default import
main.ts:run -> lib.ts:helper import x2
main.ts:run -> lib.ts:limits.check import
main.ts:run -> main.ts:local exact
view.tsx:List -> view.tsx:Row exact`},
		{"javascript", resolve.CallCounts{Exact: 3, Import: 3, Name: 1, External: 2, Unresolved: 5}, ``, `
main.js:<module> -> main.js:main exact
main.js:Animal.speak -> main.js:Animal.sound exact
main.js:main -> main.js:Animal exact
main.js:main -> main.js:Animal.speak import
main.js:main -> tools.js:trim import x2
page.js:show -> page.js:Menu.unfold name`},
		{"python", resolve.CallCounts{Exact: 9, Import: 7, Name: 1, External: 3, Unresolved: 2}, `main.py#Child extends pkg/service.py#Service`, `
main.py:<module> -> main.py:main exact
main.py:Child.__init__ -> pkg/service.py:Service.__init__ exact
main.py:Child.go -> main.py:Child.go.inner exact
main.py:Child.go -> pkg/models.py:Item.save import
main.py:Child.go -> pkg/service.py:Service.stop exact
main.py:Child.go.inner -> pkg/service.py:make import
main.py:main -> main.py:Child.__init__ exact
main.py:main -> main.py:Child.go import
main.py:main -> pkg/models.py:Item.archive name
main.py:main -> pkg/service.py:Service.stop import x2
main.py:main -> pkg/service.py:make import x2
pkg/models.py:Item.save -> pkg/models.py:Item.archive exact
pkg/service.py:Service.build -> pkg/service.py:Service.__init__ exact
pkg/service.py:Service.create -> pkg/service.py:Service.build exact
pkg/service.py:make -> pkg/service.py:Service.__init__ exact`},
		{"php", resolve.CallCounts{Exact: 9, Import: 8, Name: 3, External: 1, Unresolved: 0}, `lib.php#Mailer extends lib.php#Base
lib.php#Smtp implements lib.php#Transport`, `
index.php:<module> -> index.php:send exact
index.php:<module> -> lib.php:Mailer.__construct exact
index.php:send -> Cart.php:Cart.total import x2
index.php:send -> lib.php:Base.create exact
index.php:send -> lib.php:Mailer.__construct exact
index.php:send -> lib.php:Mailer.mail import x4
index.php:send -> lib.php:Queue.onlyHere name
index.php:send -> lib.php:Smtp.transmit import
index.php:send -> lib.php:helper import
lib.php:Base.__construct -> lib.php:Base.boot exact
lib.php:Base.create -> lib.php:Base.__construct import
lib.php:Mailer.__construct -> lib.php:Base.__construct exact
lib.php:Mailer.__construct -> lib.php:Mailer.check exact
lib.php:Mailer.mail -> lib.php:Base.boot exact
lib.php:Mailer.mail -> lib.php:Mailer.check exact
lib.php:Mailer.mail -> lib.php:Queue.push import`},
		{"c", resolve.CallCounts{Exact: 4, Import: 2, Name: 1, External: 2, Unresolved: 0}, ``, `
main.c:main -> main.c:local exact
main.c:main -> main.c:run exact
main.c:run -> main.c:local exact
main.c:run -> other.c:undeclared name
main.c:run -> util.c:util_sum import
util.c:util_sum -> util.c:local exact
util.c:util_sum -> util.h:util_min import`},
		{"cpp", resolve.CallCounts{Exact: 8, Import: 8, Name: 1, External: 2, Unresolved: 0}, `shape.h#geo::Square extends shape.h#geo::Shape`, `
main.cc:Holder::run -> main.cc:Holder::once exact
main.cc:Holder::run -> shape.h:geo::Square::area import
main.cc:main -> main.cc:Holder::run import
main.cc:main -> shape.cc:geo::Shape::parse exact
main.cc:main -> shape.cc:geo::total import
main.cc:main -> shape.h:geo::Shape::sides import
main.cc:main -> shape.h:geo::Square::Square exact x2
main.cc:main -> shape.h:geo::twice import
main.cc:main -> util.c:util_sum import
main.cc:main -> util.h:scale name of 2
main.cc:main -> util.h:scale name of 2
shape.cc:geo::Shape::parse -> shape.cc:geo::unit exact
shape.cc:geo::Shape::parse -> shape.h:geo::Square::Square exact
shape.cc:geo::total -> shape.h:geo::Shape::sides import
shape.cc:geo::total -> shape.h:geo::Square::area import
shape.h:geo::Square::Square -> shape.h:geo::Shape::Shape exact
shape.h:geo::Square::area -> shape.h:geo::Shape::sides exact`},
		{"csharp", resolve.CallCounts{Exact: 11, Import: 4, Name: 4, External: 3, Unresolved: 0}, `Data.cs#Repo extends Data.cs#Base
Data.cs#Repo implements Data.cs#IStore`, `
Data.cs:Repo.Create -> Data.cs:Repo.Repo exact
Data.cs:Repo.Load -> Data.cs:Repo.Load name of 2
Data.cs:Repo.Load -> Data.cs:Repo.Load name of 2
Data.cs:Repo.Repo -> Data.cs:Base.Base exact
Data.cs:Repo.Save -> Data.cs:Base.Flush exact x2
Program.cs:<module> -> Data.cs:Repo.Repo exact
Program.cs:Program.Go -> Data.cs:Odd.Rarely name
Program.cs:Program.Go -> Data.cs:Repo.Load name x2 of 2
Program.cs:Program.Go -> Data.cs:Repo.Load name x2 of 2
Program.cs:Program.Go -> Data.cs:Repo.Save import
Program.cs:Program.Go -> Program.cs:Program.Go.Local exact
Program.cs:Program.Go -> Program.cs:Program.Init exact
Program.cs:Program.Go.Local -> Program.cs:Program.Init exact
Program.cs:Program.Main -> Data.cs:Repo.Create import
Program.cs:Program.Main -> Data.cs:Repo.Repo exact
Program.cs:Program.Main -> Data.cs:Repo.Save import
Program.cs:Program.Main -> Program.cs:Program.Go import
Program.cs:Program.Main -> Program.cs:Program.Program exact
Program.cs:Program.Program -> Program.cs:Program.Init exact`},
	} {
		t.Run(tt.dir, func(t *testing.T) {
			_, g := resolve.All(fixture(t, "../../testdata/calls/"+tt.dir))
			check(t, "calls", callLines(t, g), tt.edges)
			var counts resolve.CallCounts
			for _, c := range g.Stats {
				counts.Add(c.CallCounts)
			}
			if counts != tt.counts {
				t.Errorf("counts %+v, want %+v", counts, tt.counts)
			}
			var inherits []string
			for _, i := range g.Inherits {
				inherits = append(inherits, i.From+map[bool]string{false: " extends ", true: " implements "}[i.Implements]+i.To)
			}
			if len(inherits) > 0 || tt.inherits != "" {
				check(t, "base types", inherits, tt.inherits)
			}
		})
	}
}
