package scaffold

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// SharedTestsIgnore keeps tests/ out of git: the integration tests there are
// temporary, to check a change while working on it.
const SharedTestsIgnore = "/tests/"

// ownTestsRule matches a .gitignore line about the whole of tests/, such as
// !/tests/, with which a project says it commits it.
var ownTestsRule = regexp.MustCompile(`(?m)^!?/?tests/?\s*$`)

// PrepareSharedTests makes sure tests/ can be used: it writes the
// SharedTestsFiles root lacks, as after a fresh clone, since git ignores
// them, and adds the folder to the .gitignore of a project made before it
// was. It returns what it did, for the user.
func PrepareSharedTests(root string) ([]string, error) {
	if _, err := WriteSharedTestsFiles(root); err != nil {
		return nil, err
	}
	return ignoreSharedTests(root)
}

// ignoreSharedTests adds SharedTestsIgnore to the project's .gitignore,
// unless git ignores tests/ already, the .gitignore says otherwise, or the
// project commits its specs.
func ignoreSharedTests(root string) ([]string, error) {
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	_, err := git("check-ignore", "-q", "--no-index", "--", "tests/new.spec.ts")
	var exit *exec.ExitError
	if err == nil || !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil, nil // ignored already, or not in git
	}
	path := filepath.Join(root, ".gitignore")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	tracked, _ := git("ls-files", "--", "tests")
	if ownTestsRule.Match(old) || strings.Contains(tracked, ".spec.") || strings.Contains(tracked, ".test.") {
		return nil, nil
	}
	src := string(old)
	if src != "" && !strings.HasSuffix(src, "\n") {
		src += "\n"
	}
	src += "\n# Temporary integration tests, to check changes while developing.\n" + SharedTestsIgnore + "\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		return nil, err
	}
	notes := []string{"Added " + SharedTestsIgnore + " to .gitignore: the integration tests there are temporary. Commit that change."}
	if tracked != "" {
		notes = append(notes, "git still tracks files in tests/; `git rm -r --cached tests` stops that and keeps them on disk.")
	}
	return notes, nil
}
