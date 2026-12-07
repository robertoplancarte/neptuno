package secrets

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/state"
)

// Prompter asks the user for values in a terminal.
type Prompter interface {
	// Choose shows question and numbered options and returns the index of
	// the one picked, def when the user just presses enter.
	Choose(question string, options []string, def int) (int, error)
	// Secret reads a value without echoing it. A pasted multi-line value,
	// such as a PEM key, comes back with its newlines.
	Secret(prompt string) (string, error)
	// Confirm asks a yes or no question.
	Confirm(question string, def bool) (bool, error)
	// Line reads a line that may be echoed, such as a key's description.
	Line(prompt string) (string, error)
}

// FillOptions configures Fill.
type FillOptions struct {
	// Root is the project root.
	Root     string
	Examples []*Example
	// Prompter asks for values. Nil means there is no terminal: every
	// missing key gets a placeholder, or its --set value.
	Prompter Prompter
	// Set are --set KEY=value values, written for missing keys without
	// asking.
	Set map[string]string
	// Placeholders also asks for, or takes from Set, the keys that hold a
	// placeholder, and replaces those lines; `neptuno secrets` does.
	Placeholders bool
	// Out gets the walkthrough and what was written. Never values.
	Out io.Writer
}

// Fill creates or completes the examples' *.local.env files: it asks for
// each missing key, or with no Prompter writes a placeholder, never
// touching a value that is set, and records the placeholders in
// .neptuno/state.json. It returns each file's status afterwards.
func Fill(opts FillOptions) ([]FileStatus, error) {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	st, err := state.Load(opts.Root)
	if err != nil {
		return nil, err
	}
	var out []FileStatus
	var noTerminal []FileStatus
	changed := false
	for _, e := range opts.Examples {
		s, err := Check(opts.Root, e, st.PlaceholderSecrets[e.Target])
		if err != nil {
			return out, err
		}
		wrote, skipped, err := fillFile(opts, s)
		if err != nil {
			fmt.Fprintf(opts.Out, "%s: %v\n", e.Target, err)
			out = append(out, s)
			continue
		}
		if wrote {
			listed := append(append([]string(nil), st.PlaceholderSecrets[e.Target]...), skipped...)
			if s, err = Check(opts.Root, e, listed); err != nil {
				return out, err
			}
			if opts.Prompter == nil && len(s.Placeholders) > 0 {
				noTerminal = append(noTerminal, s)
			}
		}
		if setPlaceholders(&st, e.Target, s.Placeholders) {
			changed = true
		}
		out = append(out, s)
	}
	if len(noTerminal) > 0 {
		fmt.Fprintln(opts.Out, "No terminal to ask for secrets, so Neptuno wrote placeholders. Fill them in:")
		for _, s := range noTerminal {
			fmt.Fprintf(opts.Out, "  %s: %s\n", s.Example.Target, strings.Join(s.Placeholders, ", "))
		}
		fmt.Fprintln(opts.Out, "Edit those files, run `neptuno secrets` in a terminal, or pass --set KEY=value to `neptuno secrets`.")
	}
	if changed {
		if err := state.Save(opts.Root, st); err != nil {
			return out, err
		}
	}
	return out, nil
}

// setPlaceholders records keys as target's placeholders, reporting whether
// that changed anything.
func setPlaceholders(st *state.State, target string, keys []string) bool {
	old := st.PlaceholderSecrets[target]
	if strings.Join(old, ",") == strings.Join(keys, ",") {
		return false
	}
	if len(keys) == 0 {
		delete(st.PlaceholderSecrets, target)
		return true
	}
	if st.PlaceholderSecrets == nil {
		st.PlaceholderSecrets = map[string][]string{}
	}
	st.PlaceholderSecrets[target] = append([]string(nil), keys...)
	return true
}

// choice is what to write for a key: a value, or its placeholder.
type choice struct {
	value       string
	placeholder bool
}

// fillFile fills in one file. It reports whether it wrote the file, and
// which keys got a placeholder.
func fillFile(opts FillOptions, s FileStatus) (bool, []string, error) {
	e := s.Example
	ask := s.Missing
	var replace []Key
	if opts.Placeholders {
		for _, name := range s.Placeholders {
			k, ok := e.Key(name)
			if !ok {
				k = Key{Name: name}
			}
			replace = append(replace, k)
		}
	}
	if len(ask)+len(replace) == 0 {
		return false, nil, nil
	}
	if err := ensureIgnored(opts.Root, e.Target, opts.Out); err != nil {
		return false, nil, err
	}

	chosen := map[string]choice{}
	var prompt []Key
	for _, k := range append(append([]Key(nil), ask...), replace...) {
		if v, ok := opts.Set[k.Name]; ok {
			chosen[k.Name] = choice{value: v}
			continue
		}
		if k.Default != "" && !s.Exists {
			chosen[k.Name] = choice{value: k.Default}
			continue
		}
		prompt = append(prompt, k)
	}
	if opts.Prompter != nil && len(prompt) > 0 {
		if err := walk(opts, s, prompt, chosen); err != nil {
			return false, nil, err
		}
	}
	var skipped []string
	for _, k := range ask {
		if _, ok := chosen[k.Name]; !ok {
			chosen[k.Name] = choice{value: k.Placeholder(), placeholder: true}
			skipped = append(skipped, k.Name)
		}
	}

	path := filepath.Join(opts.Root, e.Target)
	var err error
	if !s.Exists {
		err = writeNew(path, e, chosen)
	} else {
		err = appendMissing(path, e, ask, chosen)
		if err == nil {
			err = replacePlaceholders(path, e, replace, chosen)
		}
	}
	if err != nil {
		return false, nil, err
	}
	report(opts, s, ask, replace, chosen)
	return true, skipped, nil
}

// report says what was written, by key name only.
func report(opts FillOptions, s FileStatus, ask, replace []Key, chosen map[string]choice) {
	var set, placeholders []string
	for _, k := range append(append([]Key(nil), ask...), replace...) {
		c, ok := chosen[k.Name]
		switch {
		case !ok:
		case c.placeholder:
			placeholders = append(placeholders, k.Name)
		default:
			set = append(set, k.Name)
		}
	}
	verb := "Added to"
	if !s.Exists {
		verb = "Wrote"
	}
	var parts []string
	if len(set) > 0 {
		parts = append(parts, "set "+strings.Join(set, ", "))
	}
	if len(placeholders) > 0 {
		parts = append(parts, "placeholder "+strings.Join(placeholders, ", "))
	}
	if len(parts) == 0 {
		return
	}
	fmt.Fprintf(opts.Out, "%s %s (mode 0600): %s\n", verb, s.Example.Target, strings.Join(parts, "; "))
}

// walk asks for each key of keys in a terminal.
func walk(opts FillOptions, s FileStatus, keys []Key, chosen map[string]choice) error {
	e, p, w := s.Example, opts.Prompter, opts.Out
	fmt.Fprintf(w, "\n%s: %s\n", e.Owner, e.Path)
	for _, line := range e.About {
		fmt.Fprintf(w, "  %s\n", line)
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Name
	}
	if !s.Exists {
		fmt.Fprintf(w, "%s doesn't exist yet. It needs: %s\n", e.Target, strings.Join(names, ", "))
	} else {
		fmt.Fprintf(w, "%s needs: %s\n", e.Target, strings.Join(names, ", "))
	}
	i, err := p.Choose("Fill them in now?", []string{
		"Yes, one by one",
		"Skip the whole file (write placeholders to fill in later)",
	}, 0)
	if err != nil {
		return err
	}
	if i == 1 {
		return nil
	}
	for _, k := range keys {
		fmt.Fprintf(w, "\n%s\n", k.Name)
		for _, line := range k.Description {
			fmt.Fprintf(w, "  %s\n", line)
		}
		sources := reuseSources(opts.Root, e.Target, k.Name)
		var options []string
		for _, src := range sources {
			options = append(options, "Reuse the value from "+src)
		}
		typeIt := len(options)
		options = append(options, "Type or paste a value (hidden)")
		skip := len(options)
		options = append(options, "Skip (write a placeholder)")
		i, err := p.Choose("Choose", options, 0)
		if err != nil {
			return err
		}
		switch {
		case i < typeIt:
			v, ok := lookup(filepath.Join(opts.Root, sources[i]), k.Name)
			if !ok {
				fmt.Fprintf(w, "  %s no longer has %s; writing a placeholder\n", sources[i], k.Name)
				continue
			}
			chosen[k.Name] = choice{value: v}
		case i == typeIt:
			v, err := p.Secret(fmt.Sprintf("  %s (input hidden; paste multi-line keys as they are; enter on its own skips): ", k.Name))
			if err != nil {
				return err
			}
			if v == "" && !k.AllowEmpty {
				fmt.Fprintln(w, "  Nothing entered; writing a placeholder")
				continue
			}
			chosen[k.Name] = choice{value: v}
		case i == skip:
		}
	}
	return nil
}

// reuseSources lists the other *.local.env files under environments/ that
// set key to a value that isn't a placeholder, sorted.
func reuseSources(root, target, key string) []string {
	matches, _ := filepath.Glob(filepath.Join(root, "environments", "*", "*.local.env"))
	sort.Strings(matches)
	var out []string
	for _, m := range matches {
		rel, err := filepath.Rel(root, m)
		if err != nil || filepath.ToSlash(rel) == target {
			continue
		}
		if v, ok := lookup(m, key); ok && v != "" && !strings.HasPrefix(v, PlaceholderPrefix) {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	return out
}

// lookup returns key's last value in the env file at path.
func lookup(path, key string) (string, bool) {
	vars, err := env.ParseFile(path)
	if err != nil {
		return "", false
	}
	v, ok := "", false
	for _, kv := range vars {
		if kv[0] == key {
			v, ok = kv[1], true
		}
	}
	return v, ok
}

// keyLines are a key's lines in a generated file: the placeholder note
// when it is one, then KEY=value.
func keyLines(owner string, k Key, c choice) []string {
	var out []string
	if c.placeholder {
		out = append(out, placeholderNote+"set this before using "+owner)
	}
	return append(out, k.Name+"="+env.Quote(c.value))
}

// writeNew creates path from the example, keeping its comments, blank
// lines and order. Optional keys nobody set are left commented out.
func writeNew(path string, e *Example, chosen map[string]choice) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# Personal values for %s, written by neptuno from %s.\n", filepath.Base(e.Target), filepath.Base(e.Path))
	fmt.Fprintf(&b, "# It is git-ignored: never commit it. Run `neptuno secrets %s` to fill in placeholders.\n\n", e.Owner)
	for _, l := range e.lines {
		if l.key < 0 {
			b.WriteString(l.raw + "\n")
			continue
		}
		k := e.Keys[l.key]
		c, ok := chosen[k.Name]
		if !ok {
			b.WriteString("# " + strings.TrimSpace(l.raw) + "\n")
			continue
		}
		for _, line := range keyLines(e.Owner, k, c) {
			b.WriteString(line + "\n")
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// appendMissing adds the missing keys to the end of an existing file,
// leaving what it has alone.
func appendMissing(path string, e *Example, keys []Key, chosen map[string]choice) error {
	if len(keys) == 0 {
		return nil
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var b strings.Builder
	if len(old) > 0 && !strings.HasSuffix(string(old), "\n") {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n# Added by neptuno from %s.\n", filepath.Base(e.Path))
	for _, k := range keys {
		for _, line := range k.Description {
			b.WriteString(strings.TrimRight("# "+line, " ") + "\n")
		}
		for _, line := range keyLines(e.Owner, k, chosen[k.Name]) {
			b.WriteString(line + "\n")
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// replacePlaceholders swaps the placeholder lines of keys that were given
// a value for KEY=value, dropping their placeholder note. Lines with a
// value that isn't a placeholder are never touched.
func replacePlaceholders(path string, e *Example, keys []Key, chosen map[string]choice) error {
	todo := map[string]string{}
	for _, k := range keys {
		if c, ok := chosen[k.Name]; ok && !c.placeholder {
			todo[k.Name] = c.value
		}
	}
	if len(todo) == 0 {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		vars, err := env.Parse(strings.NewReader(trimmed))
		if err != nil || len(vars) != 1 {
			out = append(out, line)
			continue
		}
		k := Key{Name: vars[0][0]}
		if ek, ok := e.Key(k.Name); ok {
			k = ek
		}
		v, ok := todo[k.Name]
		if !ok || !IsPlaceholder(k, vars[0][1], true) {
			out = append(out, line)
			continue
		}
		if n := len(out); n > 0 && strings.HasPrefix(strings.TrimSpace(out[n-1]), placeholderNote) {
			out = out[:n-1]
		}
		out = append(out, k.Name+"="+env.Quote(v)+"\n")
	}
	return writeReplacing(path, strings.Join(out, ""))
}

// writeReplacing writes content to path through a temporary file, with
// mode 0600.
func writeReplacing(path, content string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// IgnorePattern is what ensureIgnored adds to .gitignore.
const IgnorePattern = "/environments/**/*.local.env"

// ensureIgnored makes sure git ignores rel before secrets go in it: when
// it doesn't, it adds IgnorePattern to the project's .gitignore and says
// so. A tracked file, or a project outside git, is left alone; the former
// is an error.
func ensureIgnored(root, rel string, out io.Writer) error {
	ignored, ok := gitIgnored(root, rel)
	if !ok || ignored {
		return nil
	}
	if exec.Command("git", "-C", root, "ls-files", "--error-unmatch", "--", rel).Run() == nil {
		return fmt.Errorf("git tracks this file, so neptuno won't put secrets in it; untrack it with `git rm --cached %s`", rel)
	}
	path := filepath.Join(root, ".gitignore")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var b strings.Builder
	if len(old) > 0 && !strings.HasSuffix(string(old), "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n# Personal env files, which hold secrets (added by neptuno).\n" + IgnorePattern + "\n")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s wasn't git-ignored, so Neptuno added %s to .gitignore. Commit that change.\n", rel, IgnorePattern)
	if ignored, ok := gitIgnored(root, rel); ok && !ignored {
		return errors.New("git still doesn't ignore this file after adding " + IgnorePattern + " to .gitignore; check its rules")
	}
	return nil
}

// gitIgnored runs git check-ignore. ok is false when git can't say, as
// outside a git repository.
func gitIgnored(root, rel string) (ignored, ok bool) {
	err := exec.Command("git", "-C", root, "check-ignore", "-q", "--", rel).Run()
	if err == nil {
		return true, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, true
	}
	return false, false
}
