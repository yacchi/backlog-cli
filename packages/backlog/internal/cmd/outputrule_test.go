package cmd

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// outputRule is one output convention enforced by TestOutputRules. A command
// file must not call the selectors of pkgPath listed in selectors (nil means
// every selector of pkgPath) under the file's local import name.
type outputRule struct {
	id        string
	pkgPath   string
	hint      string
	selectors map[string]bool
}

// outputAllowKeyword starts an exception marker: `// outputrule:allow <rule-id> <reason>`.
const outputAllowKeyword = "outputrule:allow"

var outputRules = []outputRule{
	{
		id:        "json-encode",
		pkgPath:   "encoding/json",
		hint:      "write command output with cmdutil.OutputJSONFromProfile or cmdutil.OutputJSONFromProfileTo so --json fields, --jq and --format apply",
		selectors: map[string]bool{"NewEncoder": true, "Marshal": true, "MarshalIndent": true},
	},
	{
		id:        "json-output-opts",
		pkgPath:   "github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil",
		hint:      "use cmdutil.OutputJSONFromProfile or cmdutil.OutputJSONFromProfileTo, which take the options from the profile",
		selectors: map[string]bool{"OutputJSON": true, "OutputJSONToStdout": true},
	},
	{
		id:      "browser-open",
		pkgPath: "github.com/pkg/browser",
		hint:    "use cmdutil.OpenWebURL so MCP mode prints the URL instead of launching a browser",
	},
}

// ruleByID returns the output rule with the given id.
func ruleByID(id string) (outputRule, bool) {
	for _, r := range outputRules {
		if r.id == id {
			return r, true
		}
	}
	return outputRule{}, false
}

// isRulePkg reports whether any output rule covers the import path p.
func isRulePkg(p string) bool {
	for _, r := range outputRules {
		if r.pkgPath == p {
			return true
		}
	}
	return false
}

// finding is one problem line with the source line it anchors to, used to sort the output.
type finding struct {
	line int
	text string
}

// checkOutputRules returns the output-rule problems of one Go source file, sorted by line.
// path is the file's path relative to internal/cmd and is used as the prefix of each problem.
func checkOutputRules(path string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	// Local import name -> package path, for the imports covered by a rule.
	localNames := map[string]string{}
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: import path %s: %w", path, imp.Path.Value, err)
		}
		if !isRulePkg(p) {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "." || imp.Name.Name == "_" {
				continue
			}
			localNames[imp.Name.Name] = p
			continue
		}
		localNames[p[strings.LastIndex(p, "/")+1:]] = p
	}

	type violation struct {
		rule outputRule
		line int
	}
	var violations []violation
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		pkg, ok := localNames[ident.Name]
		if !ok {
			return true
		}
		for _, r := range outputRules {
			if r.pkgPath != pkg {
				continue
			}
			if r.selectors != nil && !r.selectors[sel.Sel.Name] {
				continue
			}
			violations = append(violations, violation{rule: r, line: fset.Position(sel.Pos()).Line})
		}
		return true
	})

	type marker struct {
		rule string
		line int
		used bool
	}
	var problems []finding
	var markers []*marker
	for _, group := range file.Comments {
		for _, c := range group.List {
			text, ok := strings.CutPrefix(c.Text, "//")
			if !ok {
				continue
			}
			body := strings.TrimLeft(text, " ")
			rest, ok := strings.CutPrefix(body, outputAllowKeyword)
			if !ok || (rest != "" && !strings.HasPrefix(rest, " ")) {
				continue
			}
			line := fset.Position(c.Pos()).Line
			var id, reason string
			if fields := strings.Fields(rest); len(fields) > 0 {
				id = fields[0]
				reason = strings.Join(fields[1:], " ")
			}
			if _, known := ruleByID(id); !known {
				problems = append(problems, finding{line, fmt.Sprintf("%s:%d: %s: unknown rule %q", path, line, outputAllowKeyword, id)})
				continue
			}
			if reason == "" {
				problems = append(problems, finding{line, fmt.Sprintf("%s:%d: %s: missing reason", path, line, outputAllowKeyword)})
				continue
			}
			markers = append(markers, &marker{rule: id, line: line})
		}
	}

	for _, v := range violations {
		suppressed := false
		for _, m := range markers {
			if m.rule == v.rule.id && (m.line == v.line || m.line == v.line-1) {
				m.used = true
				suppressed = true
			}
		}
		if !suppressed {
			problems = append(problems, finding{v.line, fmt.Sprintf("%s:%d: %s: %s", path, v.line, v.rule.id, v.rule.hint)})
		}
	}
	for _, m := range markers {
		if !m.used {
			problems = append(problems, finding{m.line, fmt.Sprintf("%s:%d: %s: unused marker for %s", path, m.line, outputAllowKeyword, m.rule)})
		}
	}

	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].line != problems[j].line {
			return problems[i].line < problems[j].line
		}
		return problems[i].text < problems[j].text
	})
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, p.text)
	}
	return out, nil
}

// collectOutputRuleFiles returns the slash-separated paths of every non-test Go file
// under fsys, skipping testdata directories, sorted.
func collectOutputRuleFiles(fsys fs.FS) ([]string, error) {
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk: %w", err)
	}
	sort.Strings(files)
	return files, nil
}

// outputRuleSubtest splits a path relative to internal/cmd into the first-level
// directory name and the rest of the path. Files directly in internal/cmd use "root".
func outputRuleSubtest(rel string) (dir, file string) {
	first, rest, ok := strings.Cut(rel, "/")
	if !ok {
		return "root", rel
	}
	return first, rest
}

// TestOutputRules guards the output convention for every command file: command
// JSON goes through cmdutil.OutputJSONFromProfile(To) and browsers open only via
// cmdutil.OpenWebURL, so --json fields, --jq, --format and MCP mode apply.
// Each file gets its own subtest, so new commands are covered automatically.
func TestOutputRules(t *testing.T) {
	fsys := os.DirFS(".")
	files, err := collectOutputRuleFiles(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Go files found under internal/cmd; walk is broken")
	}

	groups := map[string][]string{}
	var dirs []string
	for _, rel := range files {
		dir, _ := outputRuleSubtest(rel)
		if _, ok := groups[dir]; !ok {
			dirs = append(dirs, dir)
		}
		groups[dir] = append(groups[dir], rel)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		t.Run(dir, func(t *testing.T) {
			for _, rel := range groups[dir] {
				_, file := outputRuleSubtest(rel)
				t.Run(file, func(t *testing.T) {
					src, err := fs.ReadFile(fsys, rel)
					if err != nil {
						t.Errorf("%v", err)
						return
					}
					problems, err := checkOutputRules(rel, src)
					if err != nil {
						t.Errorf("%v", err)
						return
					}
					for _, p := range problems {
						t.Errorf("%s", p)
					}
				})
			}
		})
	}
}

// outputRuleProblem builds the expected problem line for rule id at line in the file x/a.go.
func outputRuleProblem(line int, id string) string {
	r, _ := ruleByID(id)
	return fmt.Sprintf("x/a.go:%d: %s: %s", line, id, r.hint)
}

// TestOutputRuleChecker tests the checker on in-memory sources and an in-memory
// file system only; it never reads repository files.
func TestOutputRuleChecker(t *testing.T) {
	tests := []struct {
		name string
		src  []string
		want []string
	}{
		{
			name: "aliased import is reported",
			src: []string{
				"package x",
				"",
				`import enc "encoding/json"`,
				"",
				"func f(v any) {",
				"\t_, _ = enc.Marshal(v)",
				"}",
			},
			want: []string{outputRuleProblem(6, "json-encode")},
		},
		{
			name: "uncalled selector is reported",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f() {",
				"\tf := json.Marshal",
				"\t_ = f",
				"}",
			},
			want: []string{outputRuleProblem(6, "json-encode")},
		},
		{
			name: "allowed selectors are not reported",
			src: []string{
				"package x",
				"",
				"import (",
				"\t\"encoding/json\"",
				"\tcmdutil \"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil\"",
				")",
				"",
				"func f(v any, w io.Writer) {",
				"\t_ = json.Unmarshal(nil, v)",
				"\t_ = json.NewDecoder(nil)",
				"\t_ = json.RawMessage(nil)",
				"\t_ = json.Valid(nil)",
				"\t_ = cmdutil.OutputJSONFromProfile(nil, nil, \"\", \"\")",
				"\t_ = cmdutil.OutputJSONFromProfileTo(nil, nil, nil, \"\", \"\")",
				"\t_ = cmdutil.OpenWebURL(\"\")",
				"}",
			},
		},
		{
			name: "dot and blank imports are not reported",
			src: []string{
				"package x",
				"",
				"import (",
				"\t. \"encoding/json\"",
				"\t_ \"github.com/pkg/browser\"",
				")",
				"",
				"func f(v any) {",
				"\t_, _ = Marshal(v)",
				"}",
			},
		},
		{
			name: "marker on the violation line suppresses it",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f(v any) {",
				"\t_, _ = json.MarshalIndent(v, \"\", \"  \") // outputrule:allow json-encode writes a file",
				"}",
			},
		},
		{
			name: "marker on the line above suppresses it",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f(v any) {",
				"\t// outputrule:allow json-encode writes a file",
				"\t_, _ = json.MarshalIndent(v, \"\", \"  \")",
				"}",
			},
		},
		{
			name: "marker two lines above does not suppress and is unused",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f(v any) {",
				"\t// outputrule:allow json-encode writes a file",
				"\t_ = 1",
				"\t_, _ = json.MarshalIndent(v, \"\", \"  \")",
				"}",
			},
			want: []string{
				"x/a.go:6: outputrule:allow: unused marker for json-encode",
				outputRuleProblem(8, "json-encode"),
			},
		},
		{
			name: "marker for another rule does not suppress",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f(v any) {",
				"\t_, _ = json.Marshal(v) // outputrule:allow browser-open opens nothing here",
				"}",
			},
			want: []string{
				outputRuleProblem(6, "json-encode"),
				"x/a.go:6: outputrule:allow: unused marker for browser-open",
			},
		},
		{
			name: "reason-less marker is reported and suppresses nothing",
			src: []string{
				"package x",
				"",
				`import "encoding/json"`,
				"",
				"func f(v any) {",
				"\t// outputrule:allow json-encode",
				"\t_, _ = json.Marshal(v)",
				"}",
			},
			want: []string{
				"x/a.go:6: outputrule:allow: missing reason",
				outputRuleProblem(7, "json-encode"),
			},
		},
		{
			name: "unknown rule is reported",
			src: []string{
				"package x",
				"",
				"// outputrule:allow json-write because",
				"",
				"func f() {}",
			},
			want: []string{`x/a.go:3: outputrule:allow: unknown rule "json-write"`},
		},
		{
			name: "marker without rule id is reported",
			src: []string{
				"package x",
				"",
				"// outputrule:allow",
				"",
				"func f() {}",
			},
			want: []string{`x/a.go:3: outputrule:allow: unknown rule ""`},
		},
		{
			name: "marker that suppresses nothing is reported",
			src: []string{
				"package x",
				"",
				"// outputrule:allow json-encode writes a file",
				"func f() {}",
			},
			want: []string{"x/a.go:3: outputrule:allow: unused marker for json-encode"},
		},
		{
			name: "browser open is reported",
			src: []string{
				"package x",
				"",
				`import "github.com/pkg/browser"`,
				"",
				"func f(u string) {",
				"\t_ = browser.OpenURL(u)",
				"}",
			},
			want: []string{outputRuleProblem(6, "browser-open")},
		},
		{
			name: "cmdutil output helpers are reported",
			src: []string{
				"package x",
				"",
				`import cmdutil "github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"`,
				"",
				"func f(w io.Writer, v any, opts any) {",
				"\tcmdutil.OutputJSON(w, v, opts)",
				"\tcmdutil.OutputJSONToStdout(v, opts)",
				"}",
			},
			want: []string{
				outputRuleProblem(6, "json-output-opts"),
				outputRuleProblem(7, "json-output-opts"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Join(tt.src, "\n") + "\n"
			got, err := checkOutputRules("x/a.go", []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("problems mismatch\n got:\n%s\nwant:\n%s",
					strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}

	t.Run("collect files skips tests and testdata", func(t *testing.T) {
		fsys := fstest.MapFS{
			"root.go":            {},
			"root_test.go":       {},
			"wiki/view.go":       {},
			"wiki/view_test.go":  {},
			"wiki/testdata/x.go": {},
			"new/sub/y.go":       {},
			"README.md":          {},
		}
		got, err := collectOutputRuleFiles(fsys)
		if err != nil {
			t.Fatal(err)
		}
		want := "new/sub/y.go root.go wiki/view.go"
		if s := strings.Join(got, " "); s != want {
			t.Errorf("collectOutputRuleFiles = %q, want %q", s, want)
		}
	})

	t.Run("subtest names", func(t *testing.T) {
		tests := []struct {
			rel, dir, file string
		}{
			{"root.go", "root", "root.go"},
			{"wiki/view.go", "wiki", "view.go"},
			{"wiki/sub/x.go", "wiki", "sub/x.go"},
		}
		for _, tt := range tests {
			dir, file := outputRuleSubtest(tt.rel)
			if dir != tt.dir || file != tt.file {
				t.Errorf("outputRuleSubtest(%q) = (%q, %q), want (%q, %q)", tt.rel, dir, file, tt.dir, tt.file)
			}
		}
	})
}
