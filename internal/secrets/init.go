package secrets

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
)

// SecretName matches the key names `neptuno secrets init` blanks by
// default.
var SecretName = regexp.MustCompile(`(?i)SECRET|TOKEN|KEY|PASSWORD|LICENSE`)

// InitOptions configures Init.
type InitOptions struct {
	Root string
	// Files are the *.local.env files to write examples for, relative to
	// Root. Empty means every one under environments/ that has none.
	Files []string
	// Prompter confirms which keys to blank and asks what each is for.
	// Nil needs Yes.
	Prompter Prompter
	// Yes takes the blanked keys without asking.
	Yes bool
	// Blank, when set, replaces the default list of keys to blank.
	Blank []string
	// Describe gives keys' purposes, written as a comment above them.
	Describe map[string]string
	Out      io.Writer
}

type localFile struct {
	rel   string
	lines []string
	keys  []string
	vals  map[string]string
}

// Init writes a *.local.env.example next to each *.local.env, with the
// values of secret-looking keys blanked, for project authors to commit.
// It never overwrites an example.
func Init(opts InitOptions) error {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	files := opts.Files
	if len(files) == 0 {
		matches, err := filepath.Glob(filepath.Join(opts.Root, "environments", "*", "*.local.env"))
		if err != nil {
			return err
		}
		sort.Strings(matches)
		for _, m := range matches {
			rel, _ := filepath.Rel(opts.Root, m)
			files = append(files, filepath.ToSlash(rel))
		}
	}
	var todo []localFile
	for _, rel := range files {
		if !strings.HasSuffix(rel, ".local.env") {
			return fmt.Errorf("%s: not a *.local.env file", rel)
		}
		if _, err := os.Stat(filepath.Join(opts.Root, rel+".example")); err == nil {
			fmt.Fprintf(opts.Out, "%s.example exists; leaving it alone\n", rel)
			continue
		}
		f, err := readLocal(opts.Root, rel)
		if err != nil {
			return err
		}
		todo = append(todo, f)
	}
	if len(todo) == 0 {
		fmt.Fprintln(opts.Out, "No *.local.env files without an example.")
		return nil
	}

	// The keys to blank, across every file.
	var all []string
	seen := map[string]bool{}
	for _, f := range todo {
		for _, k := range f.keys {
			if !seen[k] {
				seen[k] = true
				all = append(all, k)
			}
		}
	}
	blank := map[string]bool{}
	if opts.Blank != nil {
		for _, k := range opts.Blank {
			blank[strings.TrimSpace(k)] = true
		}
	} else {
		for _, k := range all {
			if SecretName.MatchString(k) {
				blank[k] = true
			}
		}
	}
	// A placeholder is never a value to commit.
	for _, f := range todo {
		for k, v := range f.vals {
			if strings.HasPrefix(v, PlaceholderPrefix) {
				blank[k] = true
			}
		}
	}
	list := func() []string {
		var out []string
		for _, k := range all {
			if blank[k] {
				out = append(out, k)
			}
		}
		return out
	}
	var kept []string
	for _, k := range all {
		if !blank[k] {
			kept = append(kept, k)
		}
	}

	fmt.Fprintf(opts.Out, "Examples get these keys with blank values: %s\n", orNone(list()))
	fmt.Fprintf(opts.Out, "and these with their current values, which will be committed: %s\n", orNone(kept))
	switch {
	case opts.Yes:
	case opts.Prompter == nil:
		return errors.New("no terminal to confirm the list: pass --yes to take it, or --blank KEY,... to choose the keys")
	default:
		i, err := opts.Prompter.Choose("Use this list?", []string{"Yes", "Choose the keys to blank", "Cancel"}, 0)
		if err != nil {
			return err
		}
		switch i {
		case 1:
			line, err := opts.Prompter.Line(fmt.Sprintf("Keys to blank, comma-separated [%s]: ", strings.Join(list(), ",")))
			if err != nil {
				return err
			}
			if line != "" {
				blank = map[string]bool{}
				for _, k := range strings.Split(line, ",") {
					blank[strings.TrimSpace(k)] = true
				}
			}
		case 2:
			return ErrCancelled
		}
	}

	describe := map[string]string{}
	for k, v := range opts.Describe {
		describe[k] = v
	}
	for _, f := range todo {
		if opts.Prompter != nil && !opts.Yes {
			for i, k := range f.keys {
				if !blank[k] || describe[k] != "" || hasComment(f.lines, f.keyLine(i)) {
					continue
				}
				d, err := opts.Prompter.Line(fmt.Sprintf("What is %s for? (shown when someone is asked for it; enter to skip): ", k))
				if err != nil {
					return err
				}
				describe[k] = d
			}
		}
		content := exampleContent(f, blank, describe)
		path := filepath.Join(opts.Root, f.rel+".example")
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err := out.WriteString(content); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		var blanked []string
		for _, k := range f.keys {
			if blank[k] {
				blanked = append(blanked, k)
			}
		}
		fmt.Fprintf(opts.Out, "Wrote %s.example (blank: %s)\n", f.rel, orNone(blanked))
	}
	fmt.Fprintln(opts.Out, "Review and commit the examples; `neptuno up` asks whoever lacks the *.local.env for its values.")
	return nil
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func readLocal(root, rel string) (localFile, error) {
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return localFile{}, err
	}
	f := localFile{rel: rel, vals: map[string]string{}}
	f.lines = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	for _, line := range f.lines {
		if k, v, ok := keyOf(line); ok {
			if _, dup := f.vals[k]; !dup {
				f.keys = append(f.keys, k)
			}
			f.vals[k] = v
		}
	}
	return f, nil
}

// keyLine is the index of the line that sets f.keys[i] first.
func (f localFile) keyLine(i int) int {
	for n, line := range f.lines {
		if k, _, ok := keyOf(line); ok && k == f.keys[i] {
			return n
		}
	}
	return -1
}

func keyOf(line string) (key, value string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", "", false
	}
	vars, err := env.Parse(strings.NewReader(t))
	if err != nil || len(vars) != 1 {
		return "", "", false
	}
	return vars[0][0], vars[0][1], true
}

func hasComment(lines []string, n int) bool {
	return n > 0 && strings.HasPrefix(strings.TrimSpace(lines[n-1]), "#") && !isNeptunoNote(lines[n-1])
}

// isNeptunoNote reports whether line is a comment neptuno secrets wrote
// into a *.local.env, which has no place in an example.
func isNeptunoNote(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range []string{placeholderNote, "# Personal values for ", "# It is git-ignored", "# Added by neptuno from "} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// exampleContent is f with blank's values removed and descriptions added.
func exampleContent(f localFile, blank map[string]bool, describe map[string]string) string {
	var b strings.Builder
	done := map[string]bool{}
	for n, line := range f.lines {
		if isNeptunoNote(line) {
			continue
		}
		k, _, ok := keyOf(line)
		if !ok {
			b.WriteString(line + "\n")
			continue
		}
		if done[k] {
			continue
		}
		done[k] = true
		if d := describe[k]; d != "" && !hasComment(f.lines, n) {
			b.WriteString("# " + d + "\n")
		}
		if blank[k] {
			b.WriteString(k + "=\n")
		} else {
			b.WriteString(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export ")) + "\n")
		}
	}
	return b.String()
}
