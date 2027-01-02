package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/patchinstall"
)

// upstreamAbletonOSC is the ideoforms/AbletonOSC commit the address check runs
// against. Bump it to follow upstream.
const upstreamAbletonOSC = "0ca68214bd62c9b5cb641ca34006cfd70ba94430"

// TestOSCAddressesAreStatic needs no network: every address Go sends has to be
// known at compile time, or the check below could not see it.
func TestOSCAddressesAreStatic(t *testing.T) {
	t.Parallel()
	if used := usedOSCAddresses(t); len(used) < 100 {
		t.Fatalf("found only %d OSC addresses; the scan is missing code", len(used))
	}
}

// TestOSCAddressesRegisteredUpstream patches the pinned AbletonOSC the way
// install-patch does and checks that it handles every address Go sends.
// AbletonOSC drops unknown addresses silently, and unit tests with a fake
// transport cannot notice.
func TestOSCAddressesRegisteredUpstream(t *testing.T) {
	if os.Getenv("ABLETONOSC_UPSTREAM_CHECK") == "" {
		t.Skip("set ABLETONOSC_UPSTREAM_CHECK=1 to fetch AbletonOSC and check OSC addresses against it")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run("git", "init", "-q", dir)
	run("git", "-C", dir, "fetch", "-q", "--depth", "1", "https://github.com/ideoforms/AbletonOSC.git", upstreamAbletonOSC)
	run("git", "-C", dir, "checkout", "-q", "FETCH_HEAD")

	source, err := fs.Sub(remoteScriptFS, "remote-script/abletonosc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := patchinstall.Install(patchinstall.Options{Source: source, Target: dir}); err != nil {
		t.Fatalf("install patch: %v", err)
	}
	registered := map[string]bool{}
	for _, addr := range strings.Fields(run("python3", "remote-script/tests/list_osc_addresses.py", dir)) {
		registered[addr] = true
	}

	used := usedOSCAddresses(t)
	var missing []string
	for addr, where := range used {
		if !registered[addr] {
			missing = append(missing, fmt.Sprintf("%s (%s)", addr, where))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("patched AbletonOSC %.7s has no handler for:\n  %s", upstreamAbletonOSC, strings.Join(missing, "\n  "))
	}
	t.Logf("%d addresses used, %d registered", len(used), len(registered))
}

// addressArg is the position of the address among the arguments of the calls
// that put one on the wire.
var addressArg = map[string]int{"Send": 1, "Query": 1, "QueryWithTimeout": 3}

type goFunc struct {
	decl *ast.FuncDecl
	pkg  string
}

type goCall struct {
	call *ast.CallExpr
	in   goFunc
}

type addressScan struct {
	fset   *token.FileSet
	funcs  map[string][]goFunc
	calls  map[string][]goCall
	consts map[string]ast.Expr // "pkg.name"
	active map[ast.Expr]bool
}

func usedOSCAddresses(t *testing.T) map[string]string {
	t.Helper()
	s := &addressScan{
		fset:   token.NewFileSet(),
		funcs:  map[string][]goFunc{},
		calls:  map[string][]goCall{},
		consts: map[string]ast.Expr{},
		active: map[ast.Expr]bool{},
	}
	used := map[string]string{}
	add := func(addr string, at ast.Node) {
		if _, ok := used[addr]; !ok {
			used[addr] = s.fset.Position(at.Pos()).String()
		}
	}

	var all []goFunc
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		pkg := filepath.ToSlash(filepath.Dir(path))
		if pkg == "internal/osc" { // the transport itself only matches addresses
			return nil
		}
		file, err := parser.ParseFile(s.fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok {
				if v, ok := stringLit(lit); ok && strings.HasPrefix(v, "/live/") && !strings.HasSuffix(v, "/") && !strings.ContainsAny(v, " %") {
					add(v, lit)
				}
			}
			return true
		})
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil {
					continue
				}
				f := goFunc{decl, pkg}
				all = append(all, f)
				s.funcs[decl.Name.Name] = append(s.funcs[decl.Name.Name], f)
				ast.Inspect(decl.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						name := calleeName(call)
						s.calls[name] = append(s.calls[name], goCall{call, f})
					}
					return true
				})
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Names) == len(vs.Values) {
						for i, name := range vs.Names {
							s.consts[pkg+"."+name.Name] = vs.Values[i]
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range all {
		ast.Inspect(f.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			i, ok := addressArg[calleeName(call)]
			if !ok || len(call.Args) <= i {
				return true
			}
			if _, isMethod := call.Fun.(*ast.SelectorExpr); !isMethod {
				return true
			}
			if filepath.ToSlash(s.fset.Position(call.Pos()).Filename) == "internal/tools/ableton_raw.go" {
				return true // the caller chooses the address
			}
			addrs, err := s.resolve(call.Args[i], f)
			if err != nil {
				t.Errorf("%s: cannot tell which OSC address is sent: %v; use a string literal", s.fset.Position(call.Pos()), err)
			}
			for _, addr := range addrs {
				add(addr, call)
			}
			return true
		})
	}
	return used
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}

func calleeName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// resolve returns every string e can hold inside f.
func (s *addressScan) resolve(e ast.Expr, f goFunc) ([]string, error) {
	if s.active[e] {
		return nil, fmt.Errorf("recursive definition")
	}
	s.active[e] = true
	defer delete(s.active, e)

	switch e := e.(type) {
	case *ast.BasicLit:
		if v, ok := stringLit(e); ok {
			return []string{v}, nil
		}
	case *ast.ParenExpr:
		return s.resolve(e.X, f)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			break
		}
		left, err := s.resolve(e.X, f)
		if err != nil {
			return nil, err
		}
		right, err := s.resolve(e.Y, f)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, l := range left {
			for _, r := range right {
				out = append(out, l+r)
			}
		}
		return out, nil
	case *ast.Ident:
		return s.resolveIdent(e.Name, f)
	case *ast.CallExpr:
		var out []string
		for _, callee := range s.funcs[calleeName(e)] {
			if callee.pkg != f.pkg {
				continue
			}
			var err error
			ast.Inspect(callee.decl.Body, func(n ast.Node) bool {
				if ret, ok := n.(*ast.ReturnStmt); ok && err == nil {
					if len(ret.Results) != 1 {
						err = fmt.Errorf("%s returns more than one value", callee.decl.Name.Name)
						return false
					}
					var vals []string
					vals, err = s.resolve(ret.Results[0], callee)
					out = append(out, vals...)
				}
				return err == nil
			})
			if err != nil {
				return nil, err
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			return s.resolveRangeField(x.Name, e.Sel.Name, e.Pos(), f)
		}
	}
	return nil, fmt.Errorf("unsupported expression at %s", s.fset.Position(e.Pos()))
}

func (s *addressScan) resolveAll(exprs []ast.Expr, f goFunc) ([]string, error) {
	var out []string
	for _, e := range exprs {
		vals, err := s.resolve(e, f)
		if err != nil {
			return nil, err
		}
		out = append(out, vals...)
	}
	return out, nil
}

func (s *addressScan) resolveIdent(name string, f goFunc) ([]string, error) {
	var assigned []ast.Expr
	var err error
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name == name {
					if len(n.Lhs) != len(n.Rhs) || (n.Tok != token.ASSIGN && n.Tok != token.DEFINE) {
						err = fmt.Errorf("unsupported assignment to %s", name)
						continue
					}
					assigned = append(assigned, n.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			for i, id := range n.Names {
				if id.Name == name && i < len(n.Values) {
					assigned = append(assigned, n.Values[i])
				}
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}

	index := 0
	for _, field := range f.decl.Type.Params.List {
		for _, param := range field.Names {
			if param.Name == name {
				out, err := s.resolveAll(assigned, f)
				if err != nil {
					return nil, err
				}
				for _, c := range s.calls[f.decl.Name.Name] {
					if index >= len(c.call.Args) {
						return nil, fmt.Errorf("call of %s at %s passes no %s", f.decl.Name.Name, s.fset.Position(c.call.Pos()), name)
					}
					vals, err := s.resolve(c.call.Args[index], c.in)
					if err != nil {
						return nil, err
					}
					out = append(out, vals...)
				}
				if len(out) == 0 {
					return nil, fmt.Errorf("nothing calls %s", f.decl.Name.Name)
				}
				return out, nil
			}
			index++
		}
	}
	if len(assigned) > 0 {
		return s.resolveAll(assigned, f)
	}
	if v, ok := s.consts[f.pkg+"."+name]; ok {
		return s.resolve(v, f)
	}
	return nil, fmt.Errorf("unknown value of %s", name)
}

// resolveRangeField handles `for _, v := range []T{{...}}` and `v.field`, and
// the same over a package-level slice literal.
func (s *addressScan) resolveRangeField(v, field string, at token.Pos, f goFunc) ([]string, error) {
	var out []string
	var err error
	found := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		loop, ok := n.(*ast.RangeStmt)
		if !ok || err != nil {
			return err == nil
		}
		if id, ok := loop.Value.(*ast.Ident); !ok || id.Name != v || at < loop.Pos() || at >= loop.End() {
			return true
		}
		found = true
		x := loop.X
		if sel, ok := x.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				x = s.consts["internal/"+pkg.Name+"."+sel.Sel.Name]
			}
		} else if id, ok := x.(*ast.Ident); ok {
			x = s.consts[f.pkg+"."+id.Name]
		}
		lit, ok := x.(*ast.CompositeLit)
		if !ok {
			err = fmt.Errorf("%s does not range over a slice literal", v)
			return false
		}
		pos := -1
		if arr, ok := lit.Type.(*ast.ArrayType); ok {
			if st, ok := arr.Elt.(*ast.StructType); ok {
				i := 0
				for _, fl := range st.Fields.List {
					for _, name := range fl.Names {
						if name.Name == field {
							pos = i
						}
						i++
					}
				}
			}
		}
		for _, elt := range lit.Elts {
			item, ok := elt.(*ast.CompositeLit)
			if !ok {
				err = fmt.Errorf("unsupported element of %s", v)
				return false
			}
			var value ast.Expr
			for i, el := range item.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok && key.Name == field {
						value = kv.Value
					}
				} else if i == pos {
					value = el
				} else if pos < 0 {
					// A named struct: its address literals are collected anyway.
					if str, ok := stringLit(el); ok && strings.HasPrefix(str, "/live/") {
						value = el
					}
				}
			}
			if value == nil {
				err = fmt.Errorf("cannot find %s.%s", v, field)
				return false
			}
			var vals []string
			if vals, err = s.resolve(value, f); err != nil {
				return false
			}
			out = append(out, vals...)
		}
		return true
	})
	if err == nil && !found {
		err = fmt.Errorf("unknown value of %s.%s", v, field)
	}
	return out, err
}
