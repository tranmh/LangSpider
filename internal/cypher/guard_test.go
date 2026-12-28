package cypher

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAllowed(t *testing.T) {
	for _, q := range []string{
		`MATCH (n) RETURN n`,
		`match (n:File {repo: $repo}) where n.path contains 'create' return n.path order by n.loc desc limit 5;`,
		"RETURN 1 ; ; \n",
		"// CREATE (n)\nMATCH (n) /* DELETE n; */ RETURN n // SET",
		`RETURN 'CREATE (n) DELETE n; LOAD CSV' AS a, "it's; SET", 'it\'s; DELETE', "\\"`,
		"MATCH (`create`)-[:CREATE]->(b:`SET`:Delete) RETURN `create`.set, b.delete, {merge: 1, set: 2} AS m",
		`MATCH (f)<-[call:CALLS]-(n) RETURN call.count, n.call`,
		`MATCH (a)-[set:CALLS]->() RETURN $create, $set`,
		`MATCH p = SHORTEST 1 (x:Function {repo: $repo}) (()-[e:CALLS WHERE e.confidence IN ['exact']]->()){1,3} (n:Function) RETURN length(p)`,
		`MATCH p = (a)-[:CALLS*1..3]->(b) RETURN p, 1.5, .5, 1e-3, 0xff, [1,2,3][0..2]`,
		`UNWIND [1,2] AS x CALL (x) { RETURN x + 1 AS y UNION RETURN x AS y } RETURN collect { MATCH (n) RETURN n LIMIT 1 }`,
		`CALL db.labels()`, `CALL db.labels`, "CALL `db`.`labels`() YIELD label RETURN label",
		`MATCH (n) CALL apoc.path.spanningTree(n, {maxLevel: 2}) YIELD path RETURN path`,
		`OPTIONAL MATCH (n) RETURN apoc.coll.toSet([1]), apoc . text /* x */ . join(['a'], ','), DateTime.Truncate('day', datetime()), date()`,
		`RETURN apoc.coll.set([1], 0, 2), apoc.map.merge({}, {}), apoc.coll.remove([1], 0)`,
		`RETURN 'größe 😀' AS a // ü`,
		`WITH 1 AS start RETURN start`,
	} {
		if _, err := CheckReadOnly(q); err != nil {
			t.Errorf("%s\n refused: %v", q, err)
		}
	}
}

func TestRefused(t *testing.T) {
	for _, tt := range []struct{ query, message string }{
		{`CREATE (n)`, "CREATE"},
		{`cReAtE (n)`, "CREATE"},
		{`MATCH (n) SET n.x = 1`, "SET"},
		{`MATCH (n) DETACH DELETE n`, "DETACH"},
		{`MATCH (n) DELETE n`, "DELETE"},
		{`MATCH (n) REMOVE n.x`, "REMOVE"},
		{`MERGE (n:X)`, "MERGE"},
		{`INSERT (:X)`, "INSERT"},
		{`MATCH (n) INSERT (:X)`, "INSERT"},
		{`MATCH (n) FOREACH (x IN [1] | SET n.a = x)`, "FOREACH"},
		// Hidden from a search for words.
		{"MATCH (n)SET/**/n.x=1", "SET"},
		{"MATCH (n)/*'*/SET n.x = '*/'", "SET"},
		{"MATCH (n) // '\nSET n.x = 1 // '", "SET"},
		{"MATCH (n) // x\rSET n.x = 1", "SET"},
		{"WITH 'a\\'' AS a CREATE (n {x: 'b'})", "CREATE"},
		{"WITH \"'\" AS a CREATE (n {x: \"'\"})", "CREATE"},
		{"WITH 1 AS `a``b` CREATE (n {x: '`'})", "CREATE"},
		{"WITH 1.CREATE (n)", "CREATE"},
		{"WITH 1CREATE (n)", "CREATE"},
		{"WITH 0x1 AS a, [1][0..] AS b CREATE (n)", "CREATE"},
		{"RETURN 1 AS set", "backticks"},
		{`CR\u0045ATE (n)`, "Unicode escapes"},
		{`WITH '\u0027 AS a CREATE (n) //' AS b RETURN b`, "Unicode escapes"},
		{"WITH 1 AS a\u00a0CREATE (n)", "Special characters"},
		{"WITH 1 AS a\u2028CREATE (n)", "Special characters"},
		{"MATCH (n) \u017fET n.x = 1", "Special characters"}, // ſ is an S in upper case
		{"MATCH (n) S\u200bET n.x = 1", "Special characters"},
		{"MATCH (n) S\x00ET n.x = 1", "Special characters"},
		{"RETURN '\xff'", "UTF-8"},
		{"RETURN 'a", "string does not end"}, {"RETURN `a", "backticks does not end"}, {"RETURN 1 /* a", "comment does not end"},
		{"RETURN 'a\\", "string does not end"}, {"RETURN $`a", "backticks does not end"},
		// Subqueries and transactions
		{`CALL { CREATE (n) RETURN n } RETURN n`, "CREATE"},
		{`CALL { CALL { MATCH (n) DELETE n } } RETURN 1`, "DELETE"},
		{`MATCH (n) CALL (n) { RETURN 1 AS x } IN TRANSACTIONS OF 5 ROWS RETURN x`, "TRANSACTIONS"},
		{`MATCH (n) CALL (n) { RETURN 1 AS x } IN 4 CONCURRENT transactions RETURN x`, "TRANSACTIONS"},
		{`CALL { USE other MATCH (n) RETURN n } RETURN n`, "USE"},
		// Several queries, and prefixes
		{`RETURN 1; CREATE (n)`, "one query"},
		{`RETURN 1;;RETURN 2`, "one query"},
		{`EXPLAIN CREATE (n)`, "EXPLAIN"}, {`profile MATCH (n) DELETE n`, "PROFILE"}, {`EXPLAIN RETURN 1`, "EXPLAIN"},
		{`CYPHER 25 CREATE (n)`, "CYPHER"},
		// Administration
		{`USE system SHOW USERS`, "USE"}, {`SHOW DATABASES`, "SHOW"}, {`SHOW PROCEDURES`, "SHOW"},
		{`ALTER USER neo4j SET PASSWORD 'x'`, "ALTER"}, {`STOP DATABASE neo4j`, "must begin"}, {`START DATABASE neo4j`, "must begin"},
		{`TERMINATE TRANSACTIONS 'x'`, "TERMINATE"}, {`GRANT ROLE x TO y`, "GRANT"}, {`ENABLE SERVER 'x'`, "must begin"},
		{`CREATE INDEX x FOR (n:X) ON (n.y)`, "CREATE"}, {`DROP CONSTRAINT file_key`, "DROP"},
		// Files and addresses
		{`LOAD CSV FROM 'file:///etc/passwd' AS l RETURN l`, "LOAD"},
		{`WITH 1 AS x LOAD/**/CSV FROM 'http://169.254.169.254/' AS l RETURN l`, "LOAD"},
		{`USING PERIODIC COMMIT LOAD CSV FROM 'x' AS l RETURN l`, "must begin"},
		// Procedures and functions
		{`CALL apoc.load.json('http://x')`, "apoc.load.json"},
		{`CALL apoc.load.json`, "apoc.load.json"},
		{"CALL `apoc`.`load`.`json`('x')", "apoc.load.json"},
		{"CALL `apoc.load.json`('x')", "apoc.load.json"},
		{"CALL apoc /* */ . // x\n load . json('x')", "apoc.load.json"},
		{`OPTIONAL CALL apoc.load.json('x') YIELD value RETURN value`, "apoc.load.json"},
		{`CALL APOC.PATH.EXPAND(1)`, "APOC.PATH.EXPAND"},
		{`CALL apoc.cypher.run('CREATE (n)', {})`, "apoc.cypher.run"},
		{`CALL apoc.cypher.doIt('CREATE (n)', {})`, "apoc.cypher.doIt"},
		{`CALL apoc.periodic.iterate('', '', {})`, "apoc.periodic"}, {`CALL apoc.export.csv.all('x', {})`, "apoc.export"},
		{`CALL apoc.trigger.list()`, "apoc.trigger"}, {`CALL apoc.systemdb.graph()`, "apoc.systemdb"}, {`CALL apoc.util.sleep(9)`, "apoc.util.sleep"},
		{`CALL dbms.listConfig()`, "dbms.listConfig"}, {`CALL dbms.components()`, "dbms.components"}, {`CALL db.createLabel('x')`, "db.createLabel"},
		{`CALL apoc.create.node(['X'], {})`, "apoc.create.node"}, {`CALL apoc.refactor.rename.label('a', 'b')`, "apoc.refactor"},
		{`CALL apoc.pathological()`, "apoc.pathological"},
		{`CALL foo()`, "foo"},
		{`RETURN apoc.cypher.runFirstColumnSingle('MATCH (n) RETURN n', {})`, "apoc.cypher"},
		{"RETURN `apoc`.cypher.`runFirstColumnSingle`('', {})", "apoc.cypher"},
		{"RETURN `apoc.cypher.runFirstColumnSingle`('', {})", "apoc.cypher"},
		{"RETURN {a: apoc.cypher /**/ .runFirstColumnMany ('', {})}", "apoc.cypher"},
		{`RETURN apoc.textual.x(1)`, "apoc.textual"},
		{`RETURN graph.byName('system')`, "graph.byName"},
		{`MATCH (n) WHERE COUNT { CALL apoc.load.json('x') YIELD value RETURN 1 } > 0 RETURN n`, "apoc.load.json"},
		{``, "empty"}, {" // x\n ;", "empty"}, {`(n)`, "must begin"}, {"`MATCH` (n)", "must begin"},
	} {
		clean, err := CheckReadOnly(tt.query)
		if err == nil {
			t.Errorf("%q passed as %q", tt.query, clean)
		} else if !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%q: got %q, want something with %q", tt.query, err, tt.message)
		}
	}
}

func TestCleanAndPosition(t *testing.T) {
	clean, err := CheckReadOnly("MATCH (n) // ü😀\n/* a\nb */ RETURN '//x';  ")
	if want := "MATCH (n)       \n    \n     RETURN '//x'"; err != nil || clean != want {
		t.Errorf("got %q, %v, want %q", clean, err, want)
	}
	_, err = CheckReadOnly("MATCH (n)\nWITH '😀' AS x SET n.x = 1")
	var e *Error
	if !errors.As(err, &e) || e.Line != 2 || e.Column != 16 {
		t.Errorf("got %+v, want line 2, column 16", e)
	}
}

func TestString(t *testing.T) {
	s := "a'b\\c\nd"
	if got, want := String(s), `'a\'b\\c\nd'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if _, err := CheckReadOnly("RETURN " + String(`x\' CREATE (n) //`)); err != nil {
		t.Error(err)
	}
}

// The database must load what the check allows, and nothing more.
func TestDatabaseLoadsTheSame(t *testing.T) {
	compose, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(compose), "procedures_allowlist: \"")
	list, _, ok := strings.Cut(rest, "\"")
	if !ok {
		t.Fatal("docker-compose.yml has no list of procedures")
	}
	got := strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(", \\\n", r) })
	var want []string
	for _, name := range append(Procedures(), Functions()...) {
		if strings.HasPrefix(name, "apoc.") {
			if strings.HasSuffix(name, ".") {
				name += "*"
			}
			want = append(want, name)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	// The wildcards for functions cover some procedures.
	want = slices.DeleteFunc(want, func(name string) bool { return strings.HasPrefix(name, "apoc.coll.") && name != "apoc.coll.*" })
	if !slices.Equal(got, want) {
		t.Errorf("docker-compose.yml:\n got  %v\n want %v", got, want)
	}
}
