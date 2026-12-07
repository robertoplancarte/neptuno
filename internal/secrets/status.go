package secrets

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
)

// FileStatus is how a *.local.env compares with its example.
type FileStatus struct {
	Example *Example
	// Exists is false when the *.local.env is missing.
	Exists bool
	// Missing are the example's required keys the file lacks, in the
	// example's order.
	Missing []Key
	// Placeholders are the keys whose value is a placeholder, in the
	// example's order and then by name.
	Placeholders []string
}

// Pending reports whether the file is missing keys.
func (s FileStatus) Pending() bool { return !s.Exists || len(s.Missing) > 0 }

// Check compares the example's *.local.env with it. listed are the keys
// state.json records as placeholders in that file.
func Check(root string, e *Example, listed []string) (FileStatus, error) {
	s := FileStatus{Example: e}
	vars, err := env.ParseFile(filepath.Join(root, e.Target))
	if errors.Is(err, fs.ErrNotExist) {
		for _, k := range e.Keys {
			if !k.Optional {
				s.Missing = append(s.Missing, k)
			}
		}
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Exists = true
	values := map[string]string{}
	for _, kv := range vars {
		values[kv[0]] = kv[1]
	}
	isListed := map[string]bool{}
	for _, k := range listed {
		isListed[k] = true
	}
	seen := map[string]bool{}
	for _, k := range e.Keys {
		v, ok := values[k.Name]
		seen[k.Name] = true
		switch {
		case !ok && !k.Optional:
			s.Missing = append(s.Missing, k)
		case ok && IsPlaceholder(k, v, isListed[k.Name]):
			s.Placeholders = append(s.Placeholders, k.Name)
		}
	}
	// Keys the file has beyond the example's.
	var extra []string
	for _, kv := range vars {
		if !seen[kv[0]] && IsPlaceholder(Key{Name: kv[0], Optional: true}, kv[1], isListed[kv[0]]) {
			seen[kv[0]] = true
			extra = append(extra, kv[0])
		}
	}
	sort.Strings(extra)
	s.Placeholders = append(s.Placeholders, extra...)
	return s, nil
}

// IsPlaceholder reports whether v, the value of k, is a placeholder: one
// that starts with CHANGEME_, or an empty one for a required key or for one
// state.json lists as skipped.
func IsPlaceholder(k Key, v string, listed bool) bool {
	if strings.HasPrefix(v, PlaceholderPrefix) {
		return true
	}
	return v == "" && (listed || !k.Optional && !k.AllowEmpty)
}

// Summary is one line naming a file's placeholders, or "" when it has none:
// "api: 2 placeholder secrets (GH_TOKEN, NPM_TOKEN) in environments/api/secrets.local.env".
func (s FileStatus) Summary() string {
	n := len(s.Placeholders)
	if n == 0 {
		return ""
	}
	names := s.Placeholders
	if n > 3 {
		names = append(names[:3:3], "...")
	}
	plural := "s"
	if n == 1 {
		plural = ""
	}
	return fmt.Sprintf("%s: %d placeholder secret%s (%s) in %s", s.Example.Owner, n, plural, strings.Join(names, ", "), s.Example.Target)
}

// Placeholders lists the placeholder keys in a repo's personal env files
// with an example, as messages name them, by file.
func placeholderFiles(root string, examples []*Example, listed map[string][]string) ([]FileStatus, error) {
	var out []FileStatus
	for _, e := range examples {
		s, err := Check(root, e, listed[e.Target])
		if err != nil {
			return nil, err
		}
		if len(s.Placeholders) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// Reminders are the lines `neptuno up` prints for the started repos'
// placeholders, one per file.
func Reminders(root string, examples []*Example, listed map[string][]string) []string {
	files, err := placeholderFiles(root, examples, listed)
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range files {
		out = append(out, s.Summary())
	}
	return out
}

// Placeholder is a key whose value in File is a placeholder.
type Placeholder struct {
	Key, File string
}

// RepoPlaceholders lists the placeholders in the env files repo gets: its
// own examples', and _shared's.
func RepoPlaceholders(root, repo string, listed map[string][]string) []Placeholder {
	examples, err := FindExamples(root, []string{repo}, func(string) bool { return true })
	if err != nil {
		return nil
	}
	files, err := placeholderFiles(root, examples, listed)
	if err != nil {
		return nil
	}
	var out []Placeholder
	for _, s := range files {
		for _, k := range s.Placeholders {
			out = append(out, Placeholder{k, s.Example.Target})
		}
	}
	return out
}
