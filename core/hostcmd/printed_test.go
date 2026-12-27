// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// notPaths are the values that stand in a printed command without quotes, with the reason they need none.
var notPaths = map[string]string{
	"FolderSELinuxType":    "a SELinux type of the policy",
	"NamedHomeSELinuxType": "a SELinux type of the policy",
	"namedHomesEquivalent": "a constant path of the product",
	"base.StateDir":        "a constant path of the product",
	"account":              "an account's name, or <account>",
	"group":                "a group's name, or <group>",
	"owner":                "an account's name, or <account>",
	"ownerSpec":            "an account and a group, by name or number",
	"dirOwner":             "an account and a group, by name or number",
	"acctSpec":             "an account and a group, by name or number",
}

// quoters are the functions whose result is a shell word already. apparmorSlug leaves only letters, digits and ._- in a name.
var quoters = []string{"Word", "Words", "apparmorSlug", "shellQuote", "shellWord"}

// value stands in a text for a value the program puts there.
const value = "\x00"

var (
	// A command of the host, to the end of the line, the code span, the clause or the parenthesis. The words that English
	// uses too count as a command only after sudo.
	hostCommand = regexp.MustCompile(`\b(?:(?:sudo|doas) (?:-\S+ )*(?:cat|cp|ln|mount|mv|rm|tee|touch|umount|useradd|usermod)|` +
		`(?:(?:sudo|doas) (?:-\S+ )*)?(?:install -d|chcon|chgrp|chmod|chown|mkdir|restorecon|rmdir|rm -|semanage fcontext|setfacl|systemctl (?:disable|enable|restart|start|stop)))\b` +
		"[^\n`;|)]*")
	// Where the prose goes on after the command.
	clauseEnd = regexp.MustCompile(`: |, | (?:or|to|as|and|gives|finishes|before) `)
	// "could not chown <path> to uid 5" says what failed.
	failure = regexp.MustCompile(`(?:could not|cannot|failed to) $`)
	// A flag, a variable or an argument that takes a path.
	pathArgument = regexp.MustCompile(`(?:[ (](?:(--)(?:[a-z]+-)*(?:backup|config|dir|feed|file|files-root|folder|home|key|out|output|path|root|socket|target)[ =]|` +
		`[A-Z][A-Z_]*_(?:CONFIG|DIR|FILE|HOME|PATH)=)|olivares (?:dr restore|license install|serve) )` + value)
	// What stands on the line before a flag to type: a command of the product, the word that asks for the flag, or only
	// other flags. Any other text, such as "read --token-file <path>: <error>", names a flag that was given.
	beforeFlag = regexp.MustCompile(`\bolivares [a-z-]+ |\b(?:[Aa]dd|[Gg]ive|[Pp]ass|[Uu]se|with) $|^(?:[ (]|` + value + `|--?[a-z-]+(?:[ =][a-z0-9]+)?)*$`)
)

// printedText is what one expression prints, with value in the place of each of its values.
type printedText struct {
	text   string
	values []ast.Expr
}

// unquotedPaths are the values of p that stand in a command as they are.
func (p printedText) unquotedPaths(quoted func(ast.Expr) bool) []ast.Expr {
	at := map[int]bool{}
	for _, m := range hostCommand.FindAllStringIndex(p.text, -1) {
		if failure.MatchString(p.text[:m[0]]) {
			continue
		}
		end := m[1]
		if c := clauseEnd.FindStringIndex(p.text[m[0]:end]); c != nil {
			// "chmod <path>: <error>" says what failed; it is no command to run.
			if strings.HasPrefix(p.text[m[0]+c[0]:], ": ") && !strings.HasPrefix(p.text[m[0]:], "sudo ") {
				continue
			}
			end = m[0] + c[0]
		} else if strings.HasSuffix(p.text[:end], ":") {
			continue
		}
		for i := m[0]; i < end; i++ {
			if p.text[i:i+1] == value {
				at[strings.Count(p.text[:i], value)] = true
			}
		}
	}
	for _, m := range pathArgument.FindAllStringSubmatchIndex(p.text, -1) {
		if flag := m[2]; flag >= 0 {
			line := p.text[strings.LastIndex(p.text[:flag], "\n")+1 : flag]
			// "--secret-file <setting>=path": the value is a setting's name.
			if !beforeFlag.MatchString(line) || strings.HasPrefix(p.text[m[1]:], "=") {
				continue
			}
		}
		at[strings.Count(p.text[:m[1]-1], value)] = true
	}
	var out []ast.Expr
	for i, v := range p.values {
		if at[i] && !quoted(v) {
			out = append(out, v)
		}
	}
	return out
}

// constText is e when it is a string, or strings added together.
func constText(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return constText(e.X)
	case *ast.BinaryExpr:
		x, okX := constText(e.X)
		y, okY := constText(e.Y)
		return x + y, okX && okY && e.Op == token.ADD
	}
	return "", false
}

var verb = regexp.MustCompile(`%[-+# 0]*(?:\[(\d+)\])?(?:\d+)?(?:\.\d+)?([a-zA-Z%])`)

// formatted is the text of a format string with its arguments; ok is false when e is not one.
func formatted(format string, args []ast.Expr) (p printedText, ok bool) {
	next, last := 0, 0
	var b strings.Builder
	for _, m := range verb.FindAllStringSubmatchIndex(format, -1) {
		b.WriteString(format[last:m[0]])
		last = m[1]
		kind := format[m[4]:m[5]]
		if kind == "%" {
			b.WriteString("%")
			continue
		}
		if m[2] >= 0 {
			n, _ := strconv.Atoi(format[m[2]:m[3]])
			next = n - 1
		}
		if next < 0 || next >= len(args) {
			return printedText{}, false
		}
		if strings.Contains("svqw", kind) {
			b.WriteString(value)
			p.values = append(p.values, args[next])
		} else {
			b.WriteString("0")
		}
		next++
	}
	b.WriteString(format[last:])
	p.text = b.String()
	return p, len(p.values) > 0
}

// added is the text of strings and values added together.
func added(e ast.Expr) (p printedText) {
	if s, ok := constText(e); ok {
		return printedText{text: s}
	}
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		x, y := added(b.X), added(b.Y)
		return printedText{x.text + y.text, append(x.values, y.values...)}
	}
	return printedText{value, []ast.Expr{e}}
}

// findUnquoted reports each command in file that prints a path as it is.
func findUnquoted(fset *token.FileSet, file *ast.File) []string {
	var found []string
	show := func(e ast.Expr) string {
		var b strings.Builder
		_ = printer.Fprint(&b, fset, e)
		return b.String()
	}
	for _, decl := range file.Decls {
		// A variable holds a shell word when everything the function assigns to it is one.
		isWord := map[string]bool{}
		var quoted func(ast.Expr) bool
		quoted = func(e ast.Expr) bool {
			switch e := e.(type) {
			case *ast.CallExpr:
				name := show(e.Fun)
				if name == "filepath.Join" {
					return !slices.ContainsFunc(e.Args, func(a ast.Expr) bool { return !quoted(a) })
				}
				return slices.Contains(quoters, name[strings.LastIndex(name, ".")+1:])
			case *ast.Ident:
				return isWord[e.Name] || notPaths[e.Name] != ""
			case *ast.SelectorExpr:
				return notPaths[show(e)] != ""
			}
			_, text := constText(e)
			return text
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == len(a.Rhs) {
				for i, l := range a.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						before, seen := isWord[id.Name]
						isWord[id.Name] = quoted(a.Rhs[i]) && (before || !seen)
					}
				}
			}
			return true
		})
		report := func(p printedText, at token.Pos) {
			for _, v := range p.unquotedPaths(quoted) {
				line := fmt.Sprintf("%s: %s", fset.Position(at), show(v))
				if !slices.Contains(found, line) {
					found = append(found, line)
				}
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				for i, a := range n.Args {
					if s, ok := constText(a); ok && strings.Contains(s, "%") {
						if p, ok := formatted(s, n.Args[i+1:]); ok {
							report(p, a.Pos())
						}
						break
					}
				}
				if s, ok := n.Fun.(*ast.SelectorExpr); ok && strings.HasSuffix(s.Sel.Name, "ln") {
					var p printedText
					for _, a := range n.Args {
						q := added(a)
						p = printedText{p.text + " " + q.text, append(p.values, q.values...)}
					}
					report(p, n.Pos())
				}
			case *ast.BinaryExpr:
				report(added(n), n.Pos())
				return n.Op != token.ADD || !strings.Contains(added(n).text, value)
			}
			return true
		})
	}
	return found
}

// Every command the product prints for an administrator to run carries its paths as shell words. This reads the product's
// own source, so a message written tomorrow is held to it too. A value that needs no quotes goes in notPaths, with its
// reason. The trees are named one by one because scripts/ci-go-reached.py reads the names: a change under one of them runs
// this test.
func TestEveryPrintedCommandQuotesItsPaths(t *testing.T) {
	files := 0
	for _, tree := range []string{"../../appliance", "../../cmd", "../../connectors", "../../core", "../../modules"} {
		err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".gen.go") {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files++
			for _, f := range findUnquoted(fset, file) {
				t.Errorf("%s stands in a printed command as it is; write it with hostcmd.Word", f)
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("read %d source files; the product has many more", files)
	}
}

func TestFindUnquotedKnowsACommandFromAMessage(t *testing.T) {
	for _, c := range []struct {
		body string
		want int
	}{
		{`fmt.Errorf("create it (sudo install -d -m 0700 %s) or pass --out in a directory", dir)`, 1},
		{`fmt.Errorf("create it (sudo install -d -m 0700 %s) or pass --out in a directory", shellQuote(dir))`, 0},
		{`fmt.Sprintf("Make the folder first: sudo install -d -o %s -g %s %s; or restore under a directory %s can write", owner, group, dir, owner)`, 1},
		{`fmt.Fprintf(w, "enable with:\n  sudo cp %s %s /etc/systemd/system/\n", a, b)`, 2},
		{`fmt.Fprintf(w, "enable with:\n  sudo cp %s /etc/systemd/system/\n", hostcmd.Words(a, b))`, 0},
		{`fmt.Errorf("if no package owns it, pass --target %s to replace it", target)`, 1},
		{`say("run olivares license connect start --data-dir " + dir + " with the identifiers")`, 1},
		{`say("sudo mount " + hostcmd.Word(p))`, 0},
		{`fmt.Println("sudo restorecon -R", dir)`, 1},
		{`word := hostcmd.Word(dir); fmt.Sprintf("sudo rm -rf %s", word)`, 0},
		{`word := hostcmd.Word(dir); word = dir; fmt.Sprintf("sudo rm -rf %s", word)`, 1},
		{"fmt.Errorf(\"%s has mode %04o: run `sudo chmod 0600 %s`\", path, mode, path)", 1},
		{`fmt.Errorf("chmod %s: %w", path, err)`, 0},
		{`fmt.Errorf("restorecon -R %s: %w: %s", path, err, out)`, 0},
		{`fmt.Errorf("mkdir parent for %s: %w", name, err)`, 0},
		{`fmt.Errorf("the mount %s is not there", path)`, 0},
		{`exec.Command("chmod", "0600", path)`, 0},
		{`add("--data-dir=" + dir)`, 0},
		{"fmt.Errorf(\"turn them off with `sudo olivares enterprise disable %s --data-dir %s --yes` first\", names, dir)", 1},
		{`fmt.Fprintf(w, "serve will run: olivares serve %s\n", strings.Join(flags, " "))`, 1},
		{`line += " --data-dir " + dir`, 1},
		{`fmt.Sprintf("%s --channel stable --data-dir %s", command, dir)`, 1},
		{`fmt.Errorf("read --token-file %s: %w", path, err)`, 0},
		{`fmt.Errorf("%s: resolve --files-root %q: %w", id, root, err)`, 0},
		{`fmt.Errorf("the owner of --data-dir %s is not the service's user: %w", dir, err)`, 0},
		{`fmt.Errorf("invalid --output %q (use text or json)", format)`, 0},
		{`fmt.Errorf("%s is secret: give it with --secret-file %s=path", name, name)`, 0},
		{`fmt.Fprintf(w, "note: could not chown %s to uid %d (%v)\n", path, uid, err)`, 0},
		{"fmt.Sprintf(\"remove it with `sudo rm %s`\", filepath.Join(base.StateDir, \"setup-token\"))", 0},
		{"fmt.Sprintf(\"remove it with `sudo rm %s`\", filepath.Join(base.StateDir, name))", 1},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "x.go", "package x\nfunc f() {\n"+c.body+"\n}\n", 0)
		if err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		if got := findUnquoted(fset, file); len(got) != c.want {
			t.Errorf("%s: found %q, want %d", c.body, got, c.want)
		}
	}
}
