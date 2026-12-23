// Package ticket keeps a developer's tickets: a branch of the same name in
// several repos, and the env values those repos get while the ticket is
// active. Each lives in tickets/<name>/, which git ignores.
package ticket

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/state"
	"gopkg.in/yaml.v3"
)

// Dir is the folder tickets are kept in, under the project root.
const Dir = "tickets"

// file describes a ticket, in its folder.
const file = "ticket.yml"

// ResetEnv is the variable that makes a repo's entrypoint.sh start from a
// fresh database.
const ResetEnv = "NEPTUNO_RESET_DB"

// Ticket is a piece of work across repos.
type Ticket struct {
	// Name is the ticket's folder.
	Name string `yaml:"-"`
	// Branch is the branch each repo in Change gets.
	Branch string `yaml:"branch"`
	// Change are the repos the ticket changes.
	Change []string `yaml:"change"`
	// Run are the repos and services `neptuno up` starts while the ticket
	// is active, along with what they depend on. Nil means Change.
	Run *[]string `yaml:"run,omitempty"`
	// Without are dependencies `neptuno up` leaves out meanwhile.
	Without []string `yaml:"without,omitempty"`
}

// Runs lists the repos and services the ticket runs.
func (t Ticket) Runs() []string {
	if t.Run != nil {
		return *t.Run
	}
	return t.Change
}

// Extra lists what the ticket runs besides the repos it changes.
func (t Ticket) Extra() []string { return minus(t.Runs(), t.Change) }

// BranchOnly lists the repos the ticket changes but doesn't run.
func (t Ticket) BranchOnly() []string { return minus(t.Change, t.Runs()) }

// SetRun has the ticket run the repos it changes, but for branchOnly, and
// extra.
func (t *Ticket) SetRun(extra, branchOnly []string) {
	runs := append(minus(t.Change, branchOnly), minus(extra, t.Change)...)
	slices.Sort(runs)
	runs = slices.Compact(runs)
	t.Run = &runs
	if slices.Equal(runs, slices.Sorted(slices.Values(t.Change))) {
		t.Run = nil
	}
}

func minus(list, drop []string) []string {
	out := []string{}
	for _, x := range list {
		if !slices.Contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}

// validName is a name that is safe as a folder.
var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// CheckName reports why name can't name a ticket.
func CheckName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%q can't name a ticket: use letters, digits, dots, dashes and underscores, and --branch for a branch such as feature/login", name)
	}
	return nil
}

// Path is the ticket's folder.
func Path(root, name string) string {
	return filepath.Join(root, Dir, name)
}

// Exists reports whether the project has the ticket.
func Exists(root, name string) bool {
	_, err := os.Stat(filepath.Join(Path(root, name), file))
	return err == nil
}

// Load reads a ticket.
func Load(root, name string) (Ticket, error) {
	t := Ticket{Name: name}
	if err := CheckName(name); err != nil {
		return t, err
	}
	b, err := os.ReadFile(filepath.Join(Path(root, name), file))
	if errors.Is(err, fs.ErrNotExist) {
		return t, fmt.Errorf("no ticket %q; `neptuno ticket list` shows them, and `neptuno ticket new %s <repo>...` creates it", name, name)
	}
	if err != nil {
		return t, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return t, fmt.Errorf("%s/%s/%s: %w", Dir, name, file, err)
	}
	if t.Branch == "" {
		t.Branch = name
	}
	if len(t.Change) == 0 {
		return t, fmt.Errorf("%s/%s/%s: change lists no repos", Dir, name, file)
	}
	slices.Sort(t.Change)
	t.Change = slices.Compact(t.Change)
	for _, name := range t.Without {
		if slices.Contains(t.Runs(), name) {
			return t, fmt.Errorf("%s/%s/%s: %s is both run and left out", Dir, t.Name, file, name)
		}
	}
	return t, nil
}

// List names the project's tickets, sorted.
func List(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, Dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && Exists(root, e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// Save writes the ticket, with an env file for each repo it changes.
func Save(root string, t Ticket) error {
	if err := os.MkdirAll(Path(root, t.Name), 0o755); err != nil {
		return err
	}
	// The folder ignores itself, so projects need no .gitignore change.
	if err := writeMissing(filepath.Join(root, Dir, ".gitignore"), "# Written by neptuno: tickets are personal.\n*\n"); err != nil {
		return err
	}
	b, err := yaml.Marshal(t)
	if err != nil {
		return err
	}
	head := "# change: repos that get the branch. run: what `neptuno up` starts, if not\n" +
		"# those. without: dependencies to leave out. After changing this, run\n" +
		"# `neptuno ticket use " + t.Name + "`.\n"
	if err := os.WriteFile(filepath.Join(Path(root, t.Name), file), append([]byte(head), b...), 0o644); err != nil {
		return err
	}
	return WriteEnvs(root, t)
}

// WriteEnvs writes the env files the ticket's repos lack, and removes those
// of repos it no longer changes, whose databases they would keep resetting.
// It never touches one the user edited.
func WriteEnvs(root string, t Ticket) error {
	paths, err := filepath.Glob(filepath.Join(Path(root, t.Name), "*.env"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		repo := strings.TrimSuffix(filepath.Base(path), ".env")
		if slices.Contains(t.Change, repo) {
			continue
		}
		if b, err := os.ReadFile(path); err == nil && string(b) == newEnv(t, repo) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	for _, repo := range t.Change {
		if err := writeMissing(filepath.Join(Path(root, t.Name), repo+".env"), newEnv(t, repo)); err != nil {
			return err
		}
	}
	return nil
}

// newEnv is the env file a repo gets when it joins the ticket.
func newEnv(t Ticket, repo string) string {
	return fmt.Sprintf(`# %[1]s's env while ticket %[2]s is active. These values beat every file in
# environments/, *.local.env included.

# Each start of %[1]s's container drops its database, migrates and seeds it.
# Delete this line, not the file, to keep its data.
%[3]s=1
`, repo, t.Name, ResetEnv)
}

func writeMissing(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}

// Remove deletes the ticket's folder. Its branches stay.
func Remove(root, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	return os.RemoveAll(Path(root, name))
}

// Resolver resolves the repos' env in the project, with the active ticket's
// values on top.
func Resolver(p *project.Project, st state.State) env.Resolver {
	r := env.Resolver{Dir: p.Path("environments")}
	if st.Ticket != nil {
		r.Overlay = Path(p.Root, st.Ticket.Name)
	}
	return r
}
