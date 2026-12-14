package cli

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
)

// runHelp runs the CLI with a fresh home and returns standard output and
// the exit code.
func runHelp(t *testing.T, env map[string]string, args ...string) (string, int) {
	t.Helper()
	home := t.TempDir()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), Env{
		Args: args,
		Getenv: func(k string) string {
			if v, ok := env[k]; ok {
				return v
			}
			if k == "HOME" || k == "AEAT_CONFIG_DIR" {
				return home
			}
			return ""
		},
		Stdout: &out, Stderr: &errOut, Version: "test",
	})
	if errOut.Len() > 0 {
		t.Errorf("%v wrote to standard error: %s", args, errOut.String())
	}
	return out.String(), code
}

// helpSubjects is every command, group and topic that aeat help knows.
func helpSubjects() [][]string {
	var all [][]string
	for path := range commands {
		all = append(all, strings.Fields(path))
	}
	for g := range groupHelp {
		all = append(all, []string{g})
	}
	for topic := range helpTopics {
		all = append(all, []string{topic})
	}
	return all
}

// The rows of a help block ("  name  what it does") start their second
// column at the same place, so the block reads as a table.
func TestHelpColumnsLineUp(t *testing.T) {
	row := regexp.MustCompile(`^  (\S+(?: \S+)*)  +\S`)
	for _, args := range append(helpSubjects(), nil) {
		help, _ := runHelp(t, nil, append([]string{"help"}, args...)...)
		for _, block := range strings.Split(help, "\n\n") {
			column := -1
			for _, line := range strings.Split(block, "\n") {
				m := row.FindStringSubmatchIndex(line)
				if m == nil {
					continue
				}
				at := m[1] - 1
				if column < 0 {
					column = at
				} else if at != column {
					t.Errorf("aeat help %s: %q starts its second column at %d, not %d", strings.Join(args, " "), line, at, column)
				}
			}
		}
	}
}

func TestHelpIsShort(t *testing.T) {
	help, code := runHelp(t, nil, "help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := strings.Count(help, "\n"); n > 30 {
		t.Fatalf("aeat help has %d lines:\n%s", n, help)
	}
	for _, args := range [][]string{nil, {"--help"}, {"-h"}} {
		if got, _ := runHelp(t, nil, args...); got != help {
			t.Errorf("aeat %v is not aeat help:\n%s", args, got)
		}
	}
	for _, topic := range []string{"aeat help json", "aeat help errors", "aeat agent-guide"} {
		if !strings.Contains(help, topic) {
			t.Errorf("aeat help does not name %s", topic)
		}
	}
}

// Help is in English whatever the language of the CLI.
func TestHelpIsTheSameInEveryLanguage(t *testing.T) {
	for _, words := range append(helpSubjects(), nil) {
		args := append([]string{"help"}, words...)
		en, code := runHelp(t, nil, append(args, "--lang", string(i18n.EN))...)
		if code != 0 {
			t.Fatalf("aeat %v: exit %d", args, code)
		}
		es, _ := runHelp(t, nil, append(args, "--lang", string(i18n.ES))...)
		env, _ := runHelp(t, map[string]string{i18n.EnvLang: string(i18n.ES)}, args...)
		if es != en || env != en {
			t.Errorf("aeat %v differs between languages:\n%s\n---\n%s", args, en, es)
		}
	}
}

func TestHelpOfACommandIsItsHelpFlag(t *testing.T) {
	for _, words := range helpSubjects() {
		if _, isTopic := helpTopics[words[0]]; isTopic {
			continue
		}
		viaHelp, code := runHelp(t, nil, append([]string{"help"}, words...)...)
		if code != 0 {
			t.Fatalf("aeat help %v: exit %d", words, code)
		}
		viaFlag, _ := runHelp(t, nil, append(words, "--help")...)
		if viaHelp != viaFlag {
			t.Errorf("aeat help %v differs from --help:\n%s\n---\n%s", words, viaHelp, viaFlag)
		}
		if strings.Contains(viaHelp, `{"`) || !strings.Contains(viaHelp, "aeat help json") || !strings.Contains(viaHelp, "aeat help errors") {
			t.Errorf("aeat help %v holds a JSON schema or does not point to the topics:\n%s", words, viaHelp)
		}
	}
}

func TestHelpJSONNamesEveryCommand(t *testing.T) {
	help, _ := runHelp(t, nil, "help", "json")
	for path := range commands {
		if path == "broker run" { // runs the broker; it prints no JSON
			continue
		}
		if !strings.Contains(help, path) {
			t.Errorf("aeat help json does not name %s", path)
		}
	}
}

// detailPackages hold the stable sub-codes of error.detail, not error codes.
var detailPackages = []string{"soap", "aeat"}

var errorCode = regexp.MustCompile(`^[a-z][a-z_]+$`)

// codesInSource is every string constant named Code... in the packages of
// internal: the error codes of the code base.
func codesInSource(t *testing.T) []string {
	t.Helper()
	var codes []string
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if slices.Contains(detailPackages, filepath.Base(filepath.Dir(path))) {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, name := range spec.Names {
				if !strings.HasPrefix(name.Name, "Code") || i >= len(spec.Values) {
					continue
				}
				if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, _ := strconv.Unquote(lit.Value); errorCode.MatchString(v) {
						codes = append(codes, v)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) < 10 {
		t.Fatalf("found only %d error codes: %v", len(codes), codes)
	}
	return codes
}

func TestHelpErrorsListsEveryErrorCode(t *testing.T) {
	help, _ := runHelp(t, nil, "help", "errors")
	lines := map[string][]string{}
	for _, l := range strings.Split(help, "\n") {
		if f := strings.Fields(l); len(f) > 2 {
			lines[f[1]] = f
		}
	}
	for _, code := range codesInSource(t) {
		f, ok := lines[code]
		if !ok {
			t.Errorf("aeat help errors does not list %s", code)
			continue
		}
		if f[0] != strconv.Itoa(exitCode(code)) {
			t.Errorf("%s: exit %s in help, %d in the code", code, f[0], exitCode(code))
		}
	}
}
