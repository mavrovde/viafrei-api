// Command licences collects the licence texts of everything a binary links, for
// the image to carry them (Dockerfile): each Go module in the build, and Go
// itself, whose runtime and standard library are in every binary.
//
//	go run ./internal/release/licences -goos linux -goarch amd64 -out DIR ./cmd/viafrei-api
//
// It asks go list which packages the binary links, reads the texts from the
// module cache and never the network, and writes them to
// DIR/MODULE@VERSION/, a package's own text (one inside the module) under the
// package's path there. NOTICE, PATENTS, COPYRIGHT and AUTHORS files go along.
//
// Exit 0 when every linked module and Go carry a licence text; 1 when one has
// none, named, with nothing to ship; 2 on a usage error or a failed go list.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// prog prefixes every message this command prints.
const prog = "licences"

var (
	// licenceFile is a file holding a licence's terms.
	licenceFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|unlicen[cs]e)([.-].*)?$`)
	// besideFile is one a licence may ask to be passed on with them.
	besideFile = regexp.MustCompile(`(?i)^(notice|patents|copyright|authors)([.-].*)?$`)
	// sourceFile is a Go file whose name begins like one of them.
	sourceFile = regexp.MustCompile(`(?i)\.go$`)
)

type module struct {
	Path, Version, Dir string
	Main               bool
}

type pkg struct {
	Dir    string
	Module *module
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(prog, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "write the texts below this directory")
	goos := fs.String("goos", "", "the binary's GOOS (default: go's own)")
	goarch := fs.String("goarch", "", "the binary's GOARCH (default: go's own)")
	goroot := fs.String("goroot", "", "the Go distribution (default: go env GOROOT)")
	dir := fs.String("C", ".", "the module to list from")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" || fs.NArg() != 1 {
		fmt.Fprintln(stderr, prog+": wants -out DIR and one main package")
		return 2
	}
	if *goroot == "" {
		b, err := goTool(*dir, nil, "env", "GOROOT")
		if err != nil {
			fmt.Fprintln(stderr, prog+":", err)
			return 2
		}
		*goroot = strings.TrimSpace(string(b))
	}
	env := []string{"CGO_ENABLED=0"}
	if *goos != "" {
		env = append(env, "GOOS="+*goos)
	}
	if *goarch != "" {
		env = append(env, "GOARCH="+*goarch)
	}
	pkgs, err := linked(*dir, env, fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, prog+":", err)
		return 2
	}
	texts, n, err := collect(pkgs, *goroot)
	if err == nil {
		err = write(texts, *out)
	}
	if err != nil {
		fmt.Fprintln(stderr, prog+":", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s: %d files of %d modules and Go\n", prog, len(texts), n)
	return 0
}

// goTool runs the go command in dir with env added.
func goTool(dir string, env []string, args ...string) ([]byte, error) {
	// by its full path: LookPath refuses a go that only a relative PATH entry finds
	bin, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Errorf("the go command: %w", err)
	}
	cmd := exec.CommandContext(context.Background(), bin, args...) // #nosec G204 -- the go command, a package the caller names
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", args[0], err, strings.TrimSpace(errs.String()))
	}
	return out.Bytes(), nil
}

// linked lists the packages of other modules the binary of main links.
func linked(dir string, env []string, main string) ([]pkg, error) {
	b, err := goTool(dir, env, "list", "-deps", "-json=Dir,Module", main)
	if err != nil {
		return nil, err
	}
	var out []pkg
	dec := json.NewDecoder(bytes.NewReader(b))
	for {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		if p.Module != nil && !p.Module.Main {
			out = append(out, p)
		}
	}
}

var errNoLicence = errors.New("linked, and without a licence file")

// collect maps each file to ship, by its path below the output directory, to
// the file it is read from, and counts the modules. A module needs a licence
// at its root; a linked package's directories inside it add their own texts.
func collect(pkgs []pkg, goroot string) (texts map[string]string, modules int, err error) {
	texts = map[string]string{}
	var missing []error
	need := func(name, dir string) {
		found, err := filesOf(dir)
		if err != nil {
			missing = append(missing, err)
			return
		}
		if !slices.ContainsFunc(found, licenceFile.MatchString) {
			missing = append(missing, fmt.Errorf("%s: %w", name, errNoLicence))
		}
		for _, f := range found {
			texts[path.Join(name, f)] = filepath.Join(dir, f)
		}
	}
	need("go", goroot)
	seen := map[string]bool{}
	for _, p := range pkgs {
		name := p.Module.Path + "@" + p.Module.Version
		if !seen[p.Module.Dir] {
			seen[p.Module.Dir] = true
			modules++
			need(name, p.Module.Dir)
		}
		for d := p.Dir; !seen[d] && strings.HasPrefix(d, p.Module.Dir+string(filepath.Separator)); d = filepath.Dir(d) {
			seen[d] = true
			found, err := filesOf(d)
			if err != nil {
				missing = append(missing, err)
			}
			for _, f := range found {
				texts[path.Join(name, filepath.ToSlash(strings.TrimPrefix(d, p.Module.Dir)), f)] = filepath.Join(d, f)
			}
		}
	}
	return texts, modules, errors.Join(missing...)
}

// filesOf are the names of dir's licence files and of those that go along.
func filesOf(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if n := e.Name(); !e.IsDir() && !sourceFile.MatchString(n) && (licenceFile.MatchString(n) || besideFile.MatchString(n)) {
			out = append(out, n)
		}
	}
	return out, nil
}

// write copies each text below out. An empty one is no licence text.
func write(texts map[string]string, out string) error {
	for to, from := range texts {
		b, err := os.ReadFile(filepath.Clean(from))
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(b)) == 0 {
			return fmt.Errorf("%s: %w: it is empty", to, errNoLicence)
		}
		dst := filepath.Join(out, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil { // #nosec G301 -- read by every user of the image
			return err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil { // #nosec G306 G703 -- read by every user of the image
			return err
		}
	}
	return nil
}
