package doctor

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// Setting is a change to lazygit's config the doctor offers.
type Setting struct {
	ID          string
	Description string
	// Path is the key in lazygit's config.yml, such as gui.showRandomTip.
	Path []string
	// Value is what the setting writes there.
	Value any
	// Recommended settings start checked when lazygit has no config yet.
	Recommended bool
	// matches says whether a value already in the config is this setting;
	// nil compares it with Value.
	matches func(v any) bool
}

// wordDiff is the diffRenderers setting: git's --color-words first, then
// delta when it is installed, then git's plain diff, cycled with |.
func wordDiff(withDelta bool) []any {
	r := []any{map[string]any{"type": "rawGit", "args": []any{"--color-words"}, "name": "color-words"}}
	if withDelta {
		r = append(r, map[string]any{"command": "delta --{{colorScheme}} --paging=never --line-numbers", "name": "delta"})
	}
	return append(r, map[string]any{"type": "rawGit", "name": "default"})
}

// Settings are the lazygit settings the doctor offers.
var Settings = []Setting{
	{
		ID: "word-diff", Description: "word diffs: changed words colored in one line (| cycles styles)",
		Path: []string{"git", "diffRenderers"}, Value: wordDiff(false), Recommended: true,
		matches: func(v any) bool {
			list, ok := v.([]any)
			if !ok || len(list) == 0 {
				return false
			}
			first, ok := list[0].(map[string]any)
			return ok && reflect.DeepEqual(first["args"], []any{"--color-words"})
		},
	},
	{
		ID: "ignore-whitespace", Description: "hide whitespace-only changes (ctrl+w shows them)",
		Path: []string{"git", "ignoreWhitespaceInDiffView"}, Value: true, Recommended: true,
	},
	{
		ID: "numstat", Description: "show +/- line counts next to each changed file",
		Path: []string{"gui", "showNumstatInFilesView"}, Value: true, Recommended: true,
	},
	{
		ID: "divergence", Description: "show how far branches are ahead of/behind their base",
		Path: []string{"gui", "showDivergenceFromBaseBranch"}, Value: "arrowAndNumber", Recommended: true,
	},
	{
		ID: "expand-panel", Description: "the focused side panel grows taller",
		Path: []string{"gui", "expandFocusedSidePanel"}, Value: true, Recommended: true,
	},
	{
		ID: "no-tips", Description: "no random tip on start",
		Path: []string{"gui", "showRandomTip"}, Value: false, Recommended: true,
	},
	{
		ID: "icons", Description: "file and branch icons (needs a Nerd Font)",
		Path: []string{"gui", "nerdFontsVersion"}, Value: "3",
	},
	{
		ID: "hide-command-log", Description: "hide the log of the git commands lazygit runs",
		Path: []string{"gui", "showCommandLog"}, Value: false,
	},
	{
		ID: "branch-hash", Description: "show commit hashes in the branches list",
		Path: []string{"gui", "showBranchCommitHash"}, Value: true,
	},
}

// LazygitConfigPath is where lazygit reads its config: the first file in
// LG_CONFIG_FILE, else lazygit/config.yml in XDG_CONFIG_HOME, else in the
// user's config folder (~/Library/Application Support on a Mac).
func LazygitConfigPath() (string, error) {
	if files := os.Getenv("LG_CONFIG_FILE"); files != "" {
		return strings.Split(files, ",")[0], nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		var err error
		if dir, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "lazygit", "config.yml"), nil
}

// LazygitConfig is lazygit's config file, kept as a YAML tree so that
// changing a few keys keeps the rest of the file and its comments.
type LazygitConfig struct {
	Path string
	doc  yaml.Node
	// Empty says the file was missing or had no settings.
	Empty bool
}

// LoadLazygitConfig reads the config at path; a missing file is empty.
func LoadLazygitConfig(path string) (*LazygitConfig, error) {
	c := &LazygitConfig{Path: path}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := yaml.Unmarshal(b, &c.doc); err != nil {
		return nil, err
	}
	if c.doc.Kind == 0 {
		c.doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	if c.root().Kind != yaml.MappingNode {
		return nil, errors.New(path + " is not a YAML mapping")
	}
	c.Empty = len(c.root().Content) == 0
	return c, nil
}

func (c *LazygitConfig) root() *yaml.Node { return c.doc.Content[0] }

// lookup returns the node at path and its parent mapping, or nil.
func (c *LazygitConfig) lookup(path []string) (node, parent *yaml.Node) {
	n := c.root()
	for _, key := range path {
		if n.Kind != yaml.MappingNode {
			return nil, nil
		}
		parent, n = n, valueOf(n, key)
		if n == nil {
			return nil, nil
		}
	}
	return n, parent
}

func valueOf(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// Has says whether the config already holds s.
func (c *LazygitConfig) Has(s Setting) bool {
	n, _ := c.lookup(s.Path)
	if n == nil {
		return false
	}
	var v any
	if n.Decode(&v) != nil {
		return false
	}
	if s.matches != nil {
		return s.matches(v)
	}
	return reflect.DeepEqual(v, s.Value)
}

// Set writes value at path, making the mappings on the way.
func (c *LazygitConfig) Set(path []string, value any) error {
	var v yaml.Node
	if err := v.Encode(value); err != nil {
		return err
	}
	n := c.root()
	for i, key := range path {
		next := valueOf(n, key)
		if i == len(path)-1 {
			if next != nil {
				*next = v
			} else {
				n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &v)
			}
			return nil
		}
		if next == nil || next.Kind != yaml.MappingNode {
			if next == nil {
				next = &yaml.Node{Kind: yaml.MappingNode}
				n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, next)
			} else {
				*next = yaml.Node{Kind: yaml.MappingNode}
			}
		}
		n = next
	}
	return nil
}

// Unset removes the key at path, and the mappings it leaves empty.
func (c *LazygitConfig) Unset(path []string) {
	for len(path) > 0 {
		_, parent := c.lookup(path)
		if parent == nil {
			return
		}
		key := path[len(path)-1]
		for i := 0; i+1 < len(parent.Content); i += 2 {
			if parent.Content[i].Value == key {
				parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
				break
			}
		}
		if len(parent.Content) > 0 {
			return
		}
		path = path[:len(path)-1]
	}
}

// Apply turns on the chosen settings and turns off the ones that are set
// but no longer chosen, putting lazygit's default back. withDelta adds
// delta to the word-diff setting's renderers.
func (c *LazygitConfig) Apply(chosen []string, withDelta bool) error {
	on := map[string]bool{}
	for _, id := range chosen {
		on[id] = true
	}
	for _, s := range Settings {
		value := s.Value
		if s.ID == "word-diff" {
			value = wordDiff(withDelta)
		}
		switch {
		case on[s.ID]:
			if err := c.Set(s.Path, value); err != nil {
				return err
			}
		case c.Has(s):
			c.Unset(s.Path)
		}
	}
	return nil
}

// Save writes the config back to its file.
func (c *LazygitConfig) Save() error {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&c.doc); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.Path, b.Bytes(), 0o644)
}
