package scaffold

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// CommandsDir holds the project's Claude Code slash commands. Neptuno adds
// a wrapper there for each command a repo ships in its own .claude/commands.
const CommandsDir = ".claude/commands"

// ClaudeItem is a skill or subagent a repo ships in repos/<repo>/.claude.
type ClaudeItem struct {
	// Name is the skill's or agent's name, from its frontmatter or else its
	// file or folder name.
	Name string
	// Description is the frontmatter's description, on one line.
	Description string
	// Path is its file, relative to the project root, such as
	// repos/api/.claude/skills/review/SKILL.md.
	Path string
}

// RepoCommand is a slash command a repo ships in repos/<repo>/.claude/commands.
type RepoCommand struct {
	// Repo is the repo that ships it.
	Repo string
	// Name is the root command that wraps it: <repo>-<path with dashes>.
	Name string
	// Source is its file, relative to the project root.
	Source string
	// Description and ArgumentHint come from its frontmatter.
	Description, ArgumentHint string
	// DisableModelInvocation is carried over, so a command that only a
	// person may start stays that way at the root.
	DisableModelInvocation bool
	// AllowedTools and Model are the command's own execution settings. The
	// wrapper only delegates, so it passes them on as instructions.
	AllowedTools, Model string
}

// RepoClaude is the Claude Code content a repo ships in repos/<repo>/.claude.
type RepoClaude struct {
	Commands []RepoCommand
	Skills   []ClaudeItem
	Agents   []ClaudeItem
}

// repoClaudeDir is a repo's own .claude folder, relative to the project root.
func repoClaudeDir(repo string) string {
	return "repos/" + repo + "/.claude"
}

// ScanRepoClaude reads the commands, skills and agents a repo ships in
// repos/<repo>/.claude. A repo without that folder has none.
func ScanRepoClaude(root, repo string) (RepoClaude, error) {
	var rc RepoClaude
	base := repoClaudeDir(repo)

	cmdDir := filepath.Join(root, filepath.FromSlash(base+"/commands"))
	err := filepath.WalkDir(cmdDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(cmdDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		fm, body, err := readFrontmatter(p)
		if err != nil {
			return err
		}
		c := RepoCommand{
			Repo:                   repo,
			Name:                   commandName(repo, rel),
			Source:                 base + "/commands/" + rel,
			Description:            oneLine(fm.string("description")),
			ArgumentHint:           oneLine(fm.argumentHint()),
			DisableModelInvocation: fm.bool("disable-model-invocation"),
			AllowedTools:           oneLine(fm.string("allowed-tools")),
			Model:                  oneLine(fm.string("model")),
		}
		if c.Description == "" {
			c.Description = firstLine(body)
		}
		rc.Commands = append(rc.Commands, c)
		return nil
	})
	if err != nil {
		return rc, err
	}

	skills, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(base+"/skills")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return rc, err
	}
	for _, e := range skills {
		rel := base + "/skills/" + e.Name() + "/SKILL.md"
		fm, _, err := readFrontmatter(filepath.Join(root, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return rc, err
		}
		rc.Skills = append(rc.Skills, item(fm, e.Name(), rel))
	}

	agents, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(base+"/agents")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return rc, err
	}
	for _, e := range agents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := base + "/agents/" + e.Name()
		fm, _, err := readFrontmatter(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return rc, err
		}
		rc.Agents = append(rc.Agents, item(fm, strings.TrimSuffix(e.Name(), ".md"), rel))
	}
	return rc, nil
}

// commandName is the root command for a repo's commands/<rel>:
// commands/foo/bar.md becomes <repo>-foo-bar, and a name that already
// starts with <repo>- keeps it once.
func commandName(repo, rel string) string {
	name := strings.ReplaceAll(strings.TrimSuffix(rel, ".md"), "/", "-")
	if strings.HasPrefix(name, repo+"-") {
		return name
	}
	return repo + "-" + name
}

func item(fm frontmatter, fallback, rel string) ClaudeItem {
	name := oneLine(fm.string("name"))
	if name == "" {
		name = fallback
	}
	return ClaudeItem{Name: name, Description: shorten(oneLine(fm.string("description")), 300), Path: rel}
}

type frontmatter map[string]any

func (f frontmatter) string(key string) string {
	switch v := f[key].(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, x := range v {
			parts = append(parts, fmt.Sprint(x))
		}
		return strings.Join(parts, ", ")
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

// argumentHint is the argument-hint as written: the common unquoted
// `argument-hint: [path]` reads as a YAML list, which it turns back into
// the brackets.
func (f frontmatter) argumentHint() string {
	if _, ok := f["argument-hint"].([]any); ok {
		return "[" + f.string("argument-hint") + "]"
	}
	return f.string("argument-hint")
}

func (f frontmatter) bool(key string) bool {
	b, _ := f[key].(bool)
	return b
}

// readFrontmatter splits a Markdown file into its YAML frontmatter and its
// body. A file without frontmatter, or with frontmatter that isn't valid
// YAML, has an empty one.
func readFrontmatter(p string) (frontmatter, string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, "", err
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return frontmatter{}, s, nil
	}
	end := strings.Index(s[4:], "\n---")
	if end < 0 {
		return frontmatter{}, s, nil
	}
	head, body := s[4:4+end], s[4+end+4:]
	body = strings.TrimPrefix(body, "\n")
	fm := frontmatter{}
	if err := yaml.Unmarshal([]byte(head), &fm); err != nil {
		// Hand-written frontmatter is often not quite YAML, such as a
		// description with ": " in it. Read it a line at a time instead.
		fm = frontmatter{}
		for _, l := range strings.Split(head, "\n") {
			k, v, ok := strings.Cut(l, ":")
			if !ok || strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") {
				continue
			}
			v = strings.TrimSpace(v)
			if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
				v = v[1 : len(v)-1]
			}
			fm[strings.TrimSpace(k)] = v
		}
		if fm.string("disable-model-invocation") == "true" {
			fm["disable-model-invocation"] = true
		}
	}
	return fm, body, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func firstLine(body string) string {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
		if l != "" && !strings.HasPrefix(l, "<!--") {
			return shorten(l, 200)
		}
	}
	return ""
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// Generated files carry a marker comment that ends in a hash of the file
// as written. Neptuno rewrites or deletes such a file only while the hash
// still matches, so a file someone edited is theirs from then on.

var markerHash = regexp.MustCompile(`\(sha256:([0-9a-f]{16})\) -->`)

const hashPlaceholder = "(sha256:) -->"

// stamp fills in the hash of a rendered file whose marker ends in
// hashPlaceholder.
func stamp(content []byte) []byte {
	sum := sha256.Sum256(content)
	return bytes.Replace(content, []byte(hashPlaceholder), []byte("(sha256:"+hex.EncodeToString(sum[:8])+") -->"), 1)
}

// unedited reports whether content carries a neptuno marker and is still
// what neptuno wrote.
func unedited(content []byte) bool {
	m := markerHash.FindSubmatchIndex(content)
	if m == nil {
		return false
	}
	blank := append(append(append([]byte{}, content[:m[0]]...), hashPlaceholder...), content[m[1]:]...)
	sum := sha256.Sum256(blank)
	return hex.EncodeToString(sum[:8]) == string(content[m[2]:m[3]])
}

// writeOwned writes content to path unless a file is there that neptuno
// didn't write or someone has edited. It reports whether it wrote.
func writeOwned(path string, content []byte, owned func(existing []byte) bool) (bool, error) {
	existing, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case bytes.Equal(existing, content):
		return false, nil
	case !owned(existing):
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, content, 0o644)
}

// wrapperPrefix starts the marker of every command wrapper, which is how
// cleanup finds them.
const wrapperPrefix = "<!-- generated by neptuno from repos/"

// CommandsResult is what WriteRepoCommands changed, with paths relative to
// the project root.
type CommandsResult struct {
	// Wrote lists the wrappers it added or updated.
	Wrote []string
	// Removed lists the wrappers it deleted because their command is gone.
	Removed []string
	// Kept lists the wrappers someone edited, or the commands of the same
	// name someone wrote, that it left in place of a wrapper.
	Kept []string
	// Warnings describe commands it couldn't wrap.
	Warnings []string
}

// WriteRepoCommands gives every command the repos ship in
// repos/<repo>/.claude/commands a wrapper in .claude/commands/<repo>-<cmd>.md
// that hands the command to the repo's subagent. It removes the wrappers
// whose command or repo is gone, and never touches a file in
// .claude/commands that it didn't write or that someone edited.
func WriteRepoCommands(root string, repos []string) (CommandsResult, error) {
	var res CommandsResult
	want := map[string]RepoCommand{}
	var names []string
	for _, repo := range repos {
		rc, err := ScanRepoClaude(root, repo)
		if err != nil {
			return res, err
		}
		for _, c := range rc.Commands {
			if prev, ok := want[c.Name]; ok {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s and %s both become /%s; only the first gets a wrapper", prev.Source, c.Source, c.Name))
				continue
			}
			want[c.Name] = c
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)

	dir := filepath.Join(root, filepath.FromSlash(CommandsDir))
	for _, name := range names {
		c := want[name]
		out, err := render("claude/command.md.tmpl", c)
		if err != nil {
			return res, err
		}
		out = stamp(out)
		rel := CommandsDir + "/" + name + ".md"
		wrote, err := writeOwned(filepath.Join(dir, name+".md"), out, unedited)
		if err != nil {
			return res, err
		}
		if wrote {
			res.Wrote = append(res.Wrote, rel)
		} else if b, _ := os.ReadFile(filepath.Join(dir, name+".md")); !bytes.Equal(b, out) {
			res.Kept = append(res.Kept, rel)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if e.IsDir() || !ok {
			continue
		}
		if _, ok := want[name]; ok {
			continue
		}
		p := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			return res, err
		}
		if !bytes.Contains(b, []byte(wrapperPrefix)) || !unedited(b) {
			continue
		}
		if err := os.Remove(p); err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, path.Join(CommandsDir, e.Name()))
	}
	return res, nil
}
