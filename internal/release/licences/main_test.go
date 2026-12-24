package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tree writes files, by path, into a new directory.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// planted is a program that links two modules: a, with a text of its own in
// a package inside it, and b through a. A third module, c, is required and
// not linked.
func planted() map[string]string {
	return map[string]string{
		"goroot/LICENSE": "Go's terms", "goroot/PATENTS": "Go's patents", "goroot/VERSION": "go1",
		"app/go.mod": "module example.org/app\n\ngo 1.27\n\nrequire (\n\texample.org/a v1.2.3\n\texample.org/b v0.1.0\n\texample.org/c v1.0.0\n)\n\n" +
			"replace (\n\texample.org/a => ../a\n\texample.org/b => ../b\n\texample.org/c => ../c\n)\n",
		"app/main.go":            "package main\n\nimport _ \"example.org/a/in/deep\"\n\nfunc main() {}\n",
		"a/go.mod":               "module example.org/a\n\ngo 1.27\n\nrequire example.org/b v0.1.0\n",
		"a/LICENSE.md":           "a's terms",
		"a/NOTICE":               "a's notice",
		"a/license.go":           "package a\n",
		"a/in/deep/deep.go":      "package deep\n\nimport _ \"example.org/b\"\n",
		"a/in/COPYING":           "the inner text",
		"a/other/LICENSE":        "a package not linked",
		"a/in/deep/licence/x.go": "package licence\n",
		"b/go.mod":               "module example.org/b\n\ngo 1.27\n",
		"b/b.go":                 "package b\n",
		"b/LICENCE":              "b's terms",
		"c/go.mod":               "module example.org/c\n\ngo 1.27\n",
		"c/c.go":                 "package c\n",
	}
}

// collectIn runs the command over the planted program in dir.
func collectIn(t *testing.T, dir string, args ...string) (code int, out, stdout, stderr string) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	out = filepath.Join(t.TempDir(), "texts")
	var o, e bytes.Buffer
	code = run(append([]string{"-C", filepath.Join(dir, "app"), "-goroot", filepath.Join(dir, "goroot"), "-out", out}, append(args, ".")...), &o, &e)
	return code, out, o.String(), e.String()
}

func TestTheTextsOfEveryLinkedModuleAreCollected(t *testing.T) {
	req.Covers(t, "SSC-017")
	code, out, stdout, stderr := collectIn(t, tree(t, planted()), "-goos", "linux", "-goarch", "arm64")
	if code != 0 || !strings.Contains(stdout, "6 files of 2 modules and Go") {
		t.Fatalf("exit %d, %q, %s", code, stdout, stderr)
	}
	got := map[string]string{}
	if err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Clean(p))
		rel, _ := filepath.Rel(out, p)
		got[filepath.ToSlash(rel)] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"go/LICENSE": "Go's terms", "go/PATENTS": "Go's patents",
		"example.org/a@v1.2.3/LICENSE.md": "a's terms", "example.org/a@v1.2.3/NOTICE": "a's notice",
		"example.org/a@v1.2.3/in/COPYING": "the inner text", "example.org/b@v0.1.0/LICENCE": "b's terms",
	}
	if len(got) != len(want) {
		t.Errorf("%d files: %v", len(got), got)
	}
	for name, body := range want {
		if got[name] != body {
			t.Errorf("%s: %q, want %q", name, got[name], body)
		}
	}
}

// A linked module, or Go, without a licence text stops the build and is
// named; nothing is written for the image to carry.
func TestALinkedModuleWithoutALicenceIsRefused(t *testing.T) {
	req.Covers(t, "SSC-017")
	for want, change := range map[string]func(map[string]string){
		"example.org/b@v0.1.0: linked, and without a licence file":    func(f map[string]string) { delete(f, "b/LICENCE") },
		"example.org/a@v1.2.3: linked, and without a licence file":    func(f map[string]string) { delete(f, "a/LICENSE.md") },
		"go: linked, and without a licence file":                      func(f map[string]string) { delete(f, "goroot/LICENSE") },
		"example.org/b@v0.1.0/LICENCE: linked, and without a licence": func(f map[string]string) { f["b/LICENCE"] = " \n" },
	} {
		files := planted()
		change(files)
		code, out, _, stderr := collectIn(t, tree(t, files))
		if code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, %s", want, code, stderr)
		}
		if _, err := os.Stat(out); err == nil && !strings.Contains(want, "LICENCE:") {
			t.Errorf("%s: texts written", want)
		}
	}
}

// TestTheServicesModulesAllCarryALicence: what the image's build runs, over
// this module's own binary, so a dependency without one fails here first.
func TestTheServicesModulesAllCarryALicence(t *testing.T) {
	req.Covers(t, "SSC-017")
	pkgs, err := linked("../../..", []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}, "./cmd/viafrei-api")
	if err != nil {
		t.Fatal(err)
	}
	texts, n, err := collect(pkgs, tree(t, map[string]string{"LICENSE": "Go's terms"}))
	if err != nil || n < 20 || len(texts) <= n {
		t.Errorf("%d texts of %d modules: %v", len(texts), n, err)
	}
	if !slices.ContainsFunc(pkgs, func(p pkg) bool { return p.Module.Path == "github.com/jackc/pgx/v5" }) {
		t.Error("the database driver is not among the linked modules")
	}
}

func TestUsageAndFailures(t *testing.T) {
	var o, e bytes.Buffer
	dir := tree(t, map[string]string{"go.mod": "module example.org/x\n\ngo 1.27\n", "file": "x", "LICENSE": "x"})
	for name, args := range map[string][]string{
		"no out":        {"."},
		"no package":    {"-out", "x"},
		"unknown flag":  {"-x"},
		"no goroot":     {"-C", filepath.Join(dir, "none"), "-out", "x", "."},
		"no such main":  {"-C", dir, "-goroot", dir, "-out", "x", "./none"},
		"go's own root": {"-C", dir, "-out", "x", "./none"},
	} {
		e.Reset()
		if code := run(args, &o, &e); code != 2 || e.Len() == 0 {
			t.Errorf("%s: exit %d, %s", name, code, e.String())
		}
	}
	// a directory that cannot be read is an error, never a module without texts
	gone := filepath.Join(dir, "gone")
	if _, _, err := collect([]pkg{{Dir: filepath.Join(gone, "in"), Module: &module{Path: "m", Dir: gone}}}, dir); err == nil || strings.Count(err.Error(), "gone") < 2 {
		t.Errorf("a module that is not there: %v", err)
	}
	ok := map[string]string{"a/LICENSE": filepath.Join(dir, "LICENSE")}
	for name, c := range map[string]struct {
		texts map[string]string
		out   string
	}{
		"source gone":    {map[string]string{"a": gone}, dir},
		"out is a file":  {ok, filepath.Join(dir, "file")},
		"name is a tree": {map[string]string{"sub": filepath.Join(dir, "LICENSE")}, tree(t, map[string]string{"sub/x": "x"})},
	} {
		if err := write(c.texts, c.out); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// output of go list that is no JSON
	bin := tree(t, map[string]string{"go": "#!/bin/sh\necho '{\"Dir\": 1'\n"})
	if err := os.Chmod(filepath.Join(bin, "go"), 0o700); err != nil { // #nosec G302 -- a script to run
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := linked(dir, nil, "."); err == nil {
		t.Error("broken JSON read")
	}
}

// The go command is taken by its full path: no go at all, and one that only a
// relative entry of PATH finds, are refused.
func TestTheGoCommandIsFoundByAFullPath(t *testing.T) {
	dir := tree(t, map[string]string{"bin/go": "#!/bin/sh\necho planted\n"})
	if err := os.Chmod(filepath.Join(dir, "bin", "go"), 0o700); err != nil { // #nosec G302 -- a script to run
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("PATH", t.TempDir())
	if _, err := goTool(dir, nil, "version"); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("no go on PATH: %v", err)
	}
	t.Setenv("PATH", "bin")
	if b, err := goTool(dir, nil, "version"); !errors.Is(err, exec.ErrDot) {
		t.Errorf("a go of a relative directory: %q, %v", b, err)
	}
}
