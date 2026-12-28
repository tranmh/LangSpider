package resolve

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"langspider/internal/lang"
	"langspider/internal/manifest"
)

// pythonResolver finds modules by trying source roots, the directories that
// would be on sys.path. What that is at run time cannot be known, so every
// plausible directory counts, and the one closest to the importing file wins.
type pythonResolver struct {
	idx      *index
	dirs     map[string]bool // directories that contain Python files, directly or below
	roots    []string
	byBase   map[string][]string // roots by distance from a directory
	declared map[string]bool     // by manifest.Key
}

func newPythonResolver(idx *index) *pythonResolver {
	r := &pythonResolver{idx: idx, dirs: map[string]bool{}, byBase: map[string][]string{}, declared: map[string]bool{}}
	roots := map[string]bool{".": true}
	for _, f := range idx.Files {
		if f.Language != "python" {
			continue
		}
		dir := path.Dir(f.Path)
		if isInit(f.Path) {
			roots[pythonBase(idx, dir)] = true
		}
		for d := range ancestors(dir) {
			if r.dirs[d] {
				break
			}
			r.dirs[d] = true
			if path.Base(d) == "src" {
				roots[d] = true
			}
		}
	}
	for _, p := range idx.Paths {
		dir := path.Dir(p)
		switch path.Base(p) {
		case "setup.py", "setup.cfg":
			roots[dir] = true
		case "pyproject.toml":
			roots[dir] = true
			for _, hint := range r.pyprojectRoots(p) {
				roots[path.Join(dir, hint)] = true
			}
		}
	}
	for root := range roots {
		if r.dirs[root] {
			r.roots = append(r.roots, root)
		}
	}
	for _, m := range idx.Manifests {
		if m.Ecosystem == manifest.PyPI {
			for _, d := range m.Dependencies {
				r.declared[manifest.Key("python", d.Name)] = true
			}
		}
	}
	return r
}

func isInit(p string) bool {
	base := path.Base(p)
	return base == "__init__.py" || base == "__init__.pyi"
}

// pythonBase returns the nearest directory from dir upwards that is not a
// package itself: the directory from which absolute imports of its modules start.
func pythonBase(idx *index, dir string) string {
	for d := range ancestors(dir) {
		if d == "." || !idx.files[path.Join(d, "__init__.py")] && !idx.files[path.Join(d, "__init__.pyi")] {
			return d
		}
	}
	return "."
}

// pyprojectRoots reads the places where a pyproject.toml names source
// directories: setuptools, poetry and pytest.
func (r *pythonResolver) pyprojectRoots(p string) []string {
	data, err := r.idx.Read(p)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if toml.Unmarshal(data, &doc) != nil {
		return nil
	}
	at := func(keys ...string) any {
		var v any = doc
		for _, k := range keys {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		return v
	}
	var roots []string
	add := func(v any) {
		switch v := v.(type) {
		case string:
			roots = append(roots, v)
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					roots = append(roots, s)
				}
			}
		}
	}
	add(at("tool", "setuptools", "package-dir", ""))
	add(at("tool", "setuptools", "packages", "find", "where"))
	add(at("tool", "pytest", "ini_options", "pythonpath"))
	packages, _ := at("tool", "poetry", "packages").([]any)
	for _, item := range packages {
		if m, ok := item.(map[string]any); ok {
			add(m["from"])
		}
	}
	return roots
}

func (r *pythonResolver) Resolve(from *lang.FileFacts, imp lang.Import) Target {
	dir := path.Dir(from.Path)
	name := strings.TrimLeft(imp.Raw, ".")
	if dots := len(imp.Raw) - len(name); dots > 0 {
		for range dots - 1 {
			if dir == "." {
				return Target{} // beyond the repo
			}
			dir = path.Dir(dir)
		}
		return Target{Files: r.module(dir, name, imp.Bindings)}
	}

	top, _, nested := strings.Cut(name, ".")
	builtin := pythonStdlib[top] || strings.HasPrefix(top, "_")
	if builtin && !nested {
		return Target{External: top, Builtin: true}
	}
	// The directory the package of the file is in, or that of a script itself;
	// then those above, from which tests in a subdirectory are usually run.
	base := pythonBase(r.idx, dir)
	for root := range ancestors(base) {
		if files := r.module(root, name, imp.Bindings); len(files) > 0 {
			return Target{Files: files}
		}
	}
	var found Target
	known := false
	for _, root := range r.rootsNear(base) {
		files := r.module(root, name, imp.Bindings)
		if len(files) == 0 {
			known = known || r.idx.files[path.Join(root, top, "__init__.py")]
			continue
		}
		if found.Files == nil {
			found.Files = files
		} else if files[0] != found.Files[0] {
			found.Ambiguous = true
			break
		}
	}
	switch {
	case found.Files != nil:
		return found
	case builtin:
		return Target{External: top, Builtin: true}
	case known: // a package of the repo without that module, perhaps generated
		return Target{}
	}
	return Target{External: r.distribution(name)}
}

func (r *pythonResolver) rootsNear(dir string) []string {
	roots, ok := r.byBase[dir]
	if !ok {
		roots = slices.Clone(r.roots)
		slices.SortFunc(roots, func(a, b string) int {
			return cmp.Or(cmp.Compare(distance(a, dir), distance(b, dir)), strings.Compare(a, b))
		})
		r.byBase[dir] = roots
	}
	return roots
}

// module returns the files that importing the bindings from a module below root
// refers to: a submodule where a binding names one, else the module itself.
func (r *pythonResolver) module(root, name string, bindings []lang.Binding) []string {
	p := path.Join(root, strings.ReplaceAll(name, ".", "/"))
	self := ""
	if name != "" {
		self = r.moduleFile(p)
	} else if init := path.Join(p, "__init__.py"); r.idx.files[init] {
		self = init // from . import x
	}
	if self != "" && !isInit(self) {
		return []string{self}
	}
	if self == "" && !r.dirs[p] {
		return nil
	}
	var files []string
	for _, b := range bindings {
		file := self
		if b.Name != "*" {
			if sub := r.moduleFile(path.Join(p, b.Name)); sub != "" {
				file = sub
			}
		}
		if file != "" && !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	return files
}

func (r *pythonResolver) moduleFile(p string) string {
	for _, c := range []string{path.Join(p, "__init__.py"), p + ".py", path.Join(p, "__init__.pyi"), p + ".pyi"} {
		if r.idx.files[c] {
			return c
		}
	}
	return ""
}

// distribution returns the package that provides a module. It is usually called
// like the top-level module; of the exceptions only well-known ones are listed.
func (r *pythonResolver) distribution(module string) string {
	top, _, _ := strings.Cut(module, ".")
	if r.declared[manifest.Key("python", top)] {
		return top
	}
	for prefix := module; prefix != ""; {
		if names := pythonDistributions[prefix]; names != nil {
			for _, name := range names {
				if r.declared[manifest.Key("python", name)] {
					return name
				}
			}
			return names[0]
		}
		i := strings.LastIndexByte(prefix, '.')
		prefix = prefix[:max(i, 0)]
	}
	return top
}

var pythonDistributions = map[string][]string{
	"attr":                  {"attrs"},
	"bs4":                   {"beautifulsoup4"},
	"Crypto":                {"pycryptodome"},
	"cv2":                   {"opencv-python", "opencv-python-headless", "opencv-contrib-python", "opencv-contrib-python-headless"},
	"dateutil":              {"python-dateutil"},
	"docx":                  {"python-docx"},
	"dotenv":                {"python-dotenv"},
	"fitz":                  {"PyMuPDF"},
	"git":                   {"GitPython"},
	"google.cloud.bigquery": {"google-cloud-bigquery"},
	"google.cloud.storage":  {"google-cloud-storage"},
	"google.genai":          {"google-genai"},
	"google.protobuf":       {"protobuf"},
	"jose":                  {"python-jose"},
	"jwt":                   {"PyJWT"},
	"magic":                 {"python-magic"},
	"multipart":             {"python-multipart"},
	"MySQLdb":               {"mysqlclient"},
	"OpenSSL":               {"pyOpenSSL"},
	"PIL":                   {"Pillow"},
	"pkg_resources":         {"setuptools"},
	"pptx":                  {"python-pptx"},
	"psycopg2":              {"psycopg2", "psycopg2-binary"},
	"serial":                {"pyserial"},
	"skimage":               {"scikit-image"},
	"sklearn":               {"scikit-learn"},
	"slugify":               {"python-slugify"},
	"yaml":                  {"PyYAML"},
	"zmq":                   {"pyzmq"},
}

// pythonStdlib lists the top-level modules of Python 3, including those removed
// in recent versions, and the ones that Python 3 renamed.
var pythonStdlib = words(`
	abc aifc annotationlib antigravity argparse array ast asynchat asyncio asyncore atexit audioop
	base64 bdb binascii binhex bisect builtins bz2 cProfile calendar cgi cgitb chunk cmath cmd code
	codecs codeop collections colorsys compileall compression concurrent configparser contextlib
	contextvars copy copyreg crypt csv ctypes curses dataclasses datetime dbm decimal difflib dis
	distutils doctest dummy_threading email encodings ensurepip enum errno faulthandler fcntl filecmp
	fileinput fnmatch formatter fractions ftplib functools gc genericpath getopt getpass gettext glob
	graphlib grp gzip hashlib heapq hmac html http idlelib imaplib imghdr imp importlib inspect io
	ipaddress itertools json keyword lib2to3 linecache locale logging lzma macpath mailbox mailcap
	marshal math mimetypes mmap modulefinder msilib msvcrt multiprocessing netrc nis nntplib nt ntpath
	nturl2path numbers opcode operator optparse os ossaudiodev parser pathlib pdb pickle pickletools
	pipes pkgutil platform plistlib poplib posix posixpath pprint profile pstats pty pwd py_compile
	pyclbr pydoc pydoc_data pyexpat queue quopri random re readline reprlib resource rlcompleter runpy
	sched secrets select selectors shelve shlex shutil signal site smtpd smtplib sndhdr socket
	socketserver spwd sqlite3 sre_compile sre_constants sre_parse ssl stat statistics string stringprep
	struct subprocess sunau symbol symtable sys sysconfig syslog tabnanny tarfile telnetlib tempfile
	termios textwrap this threading time timeit tkinter token tokenize tomllib trace traceback
	tracemalloc tty turtle turtledemo types typing unicodedata unittest urllib uu uuid venv warnings
	wave weakref webbrowser winreg winsound wsgiref xdrlib xml xmlrpc zipapp zipfile zipimport zlib
	zoneinfo
	urllib2 urlparse ConfigParser StringIO cStringIO Queue cPickle httplib commands exceptions HTMLParser
	SocketServer SimpleHTTPServer BaseHTTPServer cookielib Cookie Tkinter tkMessageBox xmlrpclib
`)
