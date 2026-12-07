// Package secrets fills in a project's git-ignored *.local.env files from
// the *.local.env.example files committed next to them.
//
// A project keeps secrets out of git by committing, say,
// environments/api/secrets.local.env.example with blank values and
// git-ignoring environments/api/secrets.local.env. Neptuno merges the
// *.local.env files into each repo's env; this package notices when one is
// missing or lacks keys its example lists, asks for the values in a
// terminal, and writes recognizable placeholders for the ones skipped, or
// for every one when there is no terminal.
//
// Values never leave the files: messages, state and errors name keys only.
package secrets

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
)

const (
	// ExampleSuffix ends the committed files that describe a *.local.env.
	ExampleSuffix = ".local.env.example"
	// PlaceholderPrefix starts the value written for a skipped key, as in
	// CHANGEME_NPM_TOKEN.
	PlaceholderPrefix = "CHANGEME_"
	// placeholderNote starts the comment written above a placeholder.
	placeholderNote = "# placeholder: "
	// SharedOwner owns the examples in environments/_shared, which every
	// repo gets.
	SharedOwner = env.SharedDir
	// ServicesDir holds examples for compose services that are not repos,
	// as environments/_services/<service>.local.env.example.
	ServicesDir = "_services"
)

// Key is one variable an example lists.
type Key struct {
	Name string
	// Default is the value the example gives, usually empty.
	Default string
	// Description is the comment lines right above the key, without "#".
	Description []string
	// Optional keys, marked with a trailing "# optional", are never asked
	// for and never count as missing.
	Optional bool
	// AllowEmpty keys, marked with a trailing "# empty-ok", get an empty
	// placeholder instead of CHANGEME_<KEY>.
	AllowEmpty bool
}

// Placeholder is the value written for the key when it is skipped.
func (k Key) Placeholder() string {
	if k.AllowEmpty {
		return ""
	}
	return PlaceholderPrefix + k.Name
}

// Example is a parsed *.local.env.example.
type Example struct {
	// Path is the example, relative to the project root, with slashes.
	Path string
	// Target is the *.local.env it describes, relative to the root.
	Target string
	// Owner is the repo or service it belongs to, or _shared.
	Owner string
	// About is the comment block at the top of the file, when a blank line
	// follows it, without "#".
	About []string
	Keys  []Key

	lines []exLine
}

type exLine struct {
	raw string
	key int // index into Keys, or -1
}

var (
	optionalMark   = regexp.MustCompile(`(?i)\s#.*\boptional\b`)
	allowEmptyMark = regexp.MustCompile(`(?i)\s#.*\bempty-ok\b`)
)

// Key returns the example's key named name.
func (e *Example) Key(name string) (Key, bool) {
	for _, k := range e.Keys {
		if k.Name == name {
			return k, true
		}
	}
	return Key{}, false
}

// ParseExample reads the example at root/rel.
func ParseExample(root, rel string) (*Example, error) {
	f, err := os.Open(filepath.Join(root, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rel = filepath.ToSlash(rel)
	e := &Example{
		Path:   rel,
		Target: strings.TrimSuffix(rel, ".example"),
		Owner:  ownerOf(rel),
	}
	var comments []string // the comment block right above the current line
	header := true        // still in the file's leading comment block
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			if header && len(comments) > 0 {
				e.About = comments
			}
			header = false
			comments = nil
			e.lines = append(e.lines, exLine{raw, -1})
			continue
		case strings.HasPrefix(line, "#"):
			comments = append(comments, strings.TrimSpace(strings.TrimPrefix(line, "#")))
			e.lines = append(e.lines, exLine{raw, -1})
			continue
		}
		header = false
		vars, err := env.Parse(strings.NewReader(line))
		if err != nil || len(vars) != 1 {
			return nil, fmt.Errorf("%s: line %d: expected KEY=VALUE", rel, n)
		}
		_, after, _ := strings.Cut(line, "=")
		k := Key{
			Name:        vars[0][0],
			Default:     vars[0][1],
			Description: comments,
			Optional:    optionalMark.MatchString(" " + after),
			AllowEmpty:  allowEmptyMark.MatchString(" " + after),
		}
		comments = nil
		e.Keys = append(e.Keys, k)
		e.lines = append(e.lines, exLine{raw, len(e.Keys) - 1})
	}
	return e, sc.Err()
}

// ownerOf names who an example under environments/ belongs to: the folder
// it is in, or for environments/_services/<service>.local.env.example, the
// service.
func ownerOf(rel string) string {
	dir := filepath.Base(filepath.Dir(filepath.FromSlash(rel)))
	if dir == ServicesDir {
		return strings.TrimSuffix(filepath.Base(rel), ExampleSuffix)
	}
	return dir
}

// FindExamples lists the examples under root/environments that apply to the
// named repos and services, sorted by path: those in environments/<name>/
// and environments/_services/<name>.local.env.example, and those in
// environments/_shared/ when any repo is among them. With no names it lists
// every example.
func FindExamples(root string, names []string, isRepo func(string) bool) ([]*Example, error) {
	matches, err := filepath.Glob(filepath.Join(root, "environments", "*", "*"+ExampleSuffix))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
		if isRepo != nil && isRepo(n) {
			want[SharedOwner] = true
		}
	}
	var out []*Example
	for _, m := range matches {
		rel, err := filepath.Rel(root, m)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 && !want[ownerOf(filepath.ToSlash(rel))] {
			continue
		}
		e, err := ParseExample(root, rel)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}
