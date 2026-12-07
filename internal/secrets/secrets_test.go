package secrets

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/state"
)

const frontendExample = `# Personal secrets for auth-service-frontend.
# Copy values from 1Password.

# GitHub token with read:packages, for the private npm registry.
NPM_TOKEN=
# Turn on the debug toolbar.
DEBUG_TOOLBAR= # optional
API_URL=http://auth-service.localhost
SENTRY_DSN= # empty-ok
`

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func gitInit(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseExample(t *testing.T) {
	root := project(t, map[string]string{"environments/web/secrets.local.env.example": frontendExample})
	e, err := ParseExample(root, "environments/web/secrets.local.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if e.Target != "environments/web/secrets.local.env" || e.Owner != "web" {
		t.Errorf("target %q owner %q", e.Target, e.Owner)
	}
	if want := []string{"Personal secrets for auth-service-frontend.", "Copy values from 1Password."}; !reflect.DeepEqual(e.About, want) {
		t.Errorf("About = %q", e.About)
	}
	want := []Key{
		{Name: "NPM_TOKEN", Description: []string{"GitHub token with read:packages, for the private npm registry."}},
		{Name: "DEBUG_TOOLBAR", Description: []string{"Turn on the debug toolbar."}, Optional: true},
		{Name: "API_URL", Default: "http://auth-service.localhost"},
		{Name: "SENTRY_DSN", AllowEmpty: true},
	}
	if !reflect.DeepEqual(e.Keys, want) {
		t.Errorf("Keys = %+v\nwant %+v", e.Keys, want)
	}
}

func TestFindExamples(t *testing.T) {
	root := project(t, map[string]string{
		"environments/_shared/npm.local.env.example":          "NPM_TOKEN=\n",
		"environments/api/secrets.local.env.example":          "GH_TOKEN=\n",
		"environments/web/secrets.local.env.example":          "NPM_TOKEN=\n",
		"environments/_services/fusionauth.local.env.example": "FUSIONAUTH_LICENSE=\n",
	})
	paths := func(names ...string) []string {
		list, err := FindExamples(root, names, func(n string) bool { return n == "api" || n == "web" })
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range list {
			out = append(out, e.Owner+":"+e.Path)
		}
		return out
	}
	if got, want := paths("web"), []string{"_shared:environments/_shared/npm.local.env.example", "web:environments/web/secrets.local.env.example"}; !reflect.DeepEqual(got, want) {
		t.Errorf("web: %v", got)
	}
	if got, want := paths("fusionauth"), []string{"fusionauth:environments/_services/fusionauth.local.env.example"}; !reflect.DeepEqual(got, want) {
		t.Errorf("fusionauth: %v", got)
	}
	if got := paths(); len(got) != 4 {
		t.Errorf("all: %v", got)
	}
}

func TestFillWithoutTerminalWritesPlaceholders(t *testing.T) {
	root := project(t, map[string]string{
		"environments/web/secrets.local.env.example": frontendExample,
	})
	gitInit(t, root)
	examples, _ := FindExamples(root, []string{"web"}, nil)
	var out bytes.Buffer
	statuses, err := Fill(FillOptions{Root: root, Examples: examples, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "environments/web/secrets.local.env")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	got := read(t, path)
	for _, want := range []string{
		"# GitHub token with read:packages, for the private npm registry.\n# placeholder: set this before using web\nNPM_TOKEN=CHANGEME_NPM_TOKEN\n",
		"# Turn on the debug toolbar.\n# DEBUG_TOOLBAR= # optional\n",
		"API_URL=http://auth-service.localhost\n",
		"# placeholder: set this before using web\nSENTRY_DSN=\n",
		"# Copy values from 1Password.\n\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %q:\n%s", want, got)
		}
	}
	// .gitignore had no rule, so one was added.
	if !strings.Contains(read(t, filepath.Join(root, ".gitignore")), IgnorePattern) {
		t.Error(".gitignore lacks the pattern")
	}
	if !strings.Contains(out.String(), "No terminal") || !strings.Contains(out.String(), "NPM_TOKEN, SENTRY_DSN") {
		t.Errorf("output: %s", out.String())
	}
	if want := []string{"NPM_TOKEN", "SENTRY_DSN"}; !reflect.DeepEqual(statuses[0].Placeholders, want) {
		t.Errorf("placeholders %v", statuses[0].Placeholders)
	}
	st, _ := state.Load(root)
	if want := []string{"NPM_TOKEN", "SENTRY_DSN"}; !reflect.DeepEqual(st.PlaceholderSecrets["environments/web/secrets.local.env"], want) {
		t.Errorf("state: %v", st.PlaceholderSecrets)
	}
	if line := statuses[0].Summary(); line != "web: 2 placeholder secrets (NPM_TOKEN, SENTRY_DSN) in environments/web/secrets.local.env" {
		t.Errorf("summary %q", line)
	}

	// A second run changes nothing.
	out.Reset()
	if _, err := Fill(FillOptions{Root: root, Examples: examples, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if read(t, path) != got || out.Len() != 0 {
		t.Errorf("second run wrote: %s", out.String())
	}
}

func TestFillAppendsOnlyMissingKeys(t *testing.T) {
	existing := "# mine\nNPM_TOKEN=\"keep=me\"\n"
	root := project(t, map[string]string{
		"environments/api/secrets.local.env.example": "NPM_TOKEN=\n# Signs tokens.\nSIGNING_KEY=\nGH_TOKEN=\n",
		"environments/api/secrets.local.env":         existing,
	})
	examples, _ := FindExamples(root, []string{"api"}, nil)
	var out bytes.Buffer
	_, err := Fill(FillOptions{Root: root, Examples: examples, Set: map[string]string{"GH_TOKEN": "gh value"}, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "environments/api/secrets.local.env")
	got := read(t, path)
	if !strings.HasPrefix(got, existing) {
		t.Errorf("existing content changed:\n%s", got)
	}
	if want := "# Signs tokens.\n# placeholder: set this before using api\nSIGNING_KEY=CHANGEME_SIGNING_KEY\nGH_TOKEN='gh value'\n"; !strings.HasSuffix(got, want) {
		t.Errorf("appended:\n%s", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	if strings.Contains(out.String(), "gh value") || strings.Contains(out.String(), "keep=me") {
		t.Errorf("output shows a value: %s", out.String())
	}
	vars, err := env.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if vars[0] != [2]string{"NPM_TOKEN", "keep=me"} {
		t.Errorf("vars %v", vars)
	}
}

// fakePrompter answers from a script.
type fakePrompter struct {
	choices []int
	secrets []string
	asked   []string
}

func (f *fakePrompter) Choose(q string, options []string, def int) (int, error) {
	f.asked = append(f.asked, q+": "+strings.Join(options, " | "))
	i := f.choices[0]
	f.choices = f.choices[1:]
	return i, nil
}

func (f *fakePrompter) Secret(prompt string) (string, error) {
	v := f.secrets[0]
	f.secrets = f.secrets[1:]
	return v, nil
}

func (f *fakePrompter) Confirm(string, bool) (bool, error) { return true, nil }
func (f *fakePrompter) Line(string) (string, error)        { return "", nil }

func TestFillAsks(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\nabc\ndef\n-----END PRIVATE KEY-----\n"
	root := project(t, map[string]string{
		"environments/api/secrets.local.env":         "NPM_TOKEN=npm-secret\n",
		"environments/web/secrets.local.env.example": "# Registry token.\nNPM_TOKEN=\nSIGNING_KEY=\nGOOGLE_SECRET=\n",
	})
	examples, _ := FindExamples(root, []string{"web"}, nil)
	p := &fakePrompter{
		// Fill in; reuse api's NPM_TOKEN; type SIGNING_KEY; skip GOOGLE_SECRET.
		choices: []int{0, 0, 0, 1},
		secrets: []string{pem},
	}
	var out bytes.Buffer
	if _, err := Fill(FillOptions{Root: root, Examples: examples, Prompter: p, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.asked[1], "Choose: Reuse the value from environments/api/secrets.local.env | Type") {
		t.Errorf("reuse not offered first: %q", p.asked[1])
	}
	if strings.Contains(p.asked[2], "Reuse") {
		t.Errorf("reuse offered for a key no other file has: %q", p.asked[2])
	}
	path := filepath.Join(root, "environments/web/secrets.local.env")
	got := read(t, path)
	if !strings.Contains(got, `SIGNING_KEY="-----BEGIN PRIVATE KEY-----\nabc\ndef\n-----END PRIVATE KEY-----\n"`) {
		t.Errorf("PEM not on one line:\n%s", got)
	}
	vars, err := env.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"NPM_TOKEN", "npm-secret"}, {"SIGNING_KEY", pem}, {"GOOGLE_SECRET", "CHANGEME_GOOGLE_SECRET"}}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("vars %q", vars)
	}
	for _, secret := range []string{"npm-secret", "abc"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("output shows a value: %s", out.String())
		}
	}
	if !strings.Contains(out.String(), "Registry token.") {
		t.Errorf("description not shown: %s", out.String())
	}

	// Later, `neptuno secrets` fills the placeholder in place.
	if _, err := Fill(FillOptions{Root: root, Examples: examples, Set: map[string]string{"GOOGLE_SECRET": "g"}, Placeholders: true}); err != nil {
		t.Fatal(err)
	}
	got = read(t, path)
	if strings.Contains(got, "placeholder:") || !strings.Contains(got, "\nGOOGLE_SECRET=g\n") {
		t.Errorf("placeholder not replaced:\n%s", got)
	}
	st, _ := state.Load(root)
	if len(st.PlaceholderSecrets) != 0 {
		t.Errorf("state still lists %v", st.PlaceholderSecrets)
	}
}

func TestFillSkipWholeFile(t *testing.T) {
	root := project(t, map[string]string{"environments/web/secrets.local.env.example": "A_TOKEN=\nB_KEY=\n"})
	examples, _ := FindExamples(root, nil, nil)
	p := &fakePrompter{choices: []int{1}}
	statuses, err := Fill(FillOptions{Root: root, Examples: examples, Prompter: p})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"A_TOKEN", "B_KEY"}; !reflect.DeepEqual(statuses[0].Placeholders, want) {
		t.Errorf("placeholders %v", statuses[0].Placeholders)
	}
	if len(p.asked) != 1 {
		t.Errorf("asked %q", p.asked)
	}
}

func TestFillRefusesTrackedFile(t *testing.T) {
	root := project(t, map[string]string{
		"environments/web/secrets.local.env.example": "A_TOKEN=\n",
		"environments/web/secrets.local.env":         "B=1\n",
	})
	gitInit(t, root)
	if out, err := exec.Command("git", "-C", root, "add", "environments/web/secrets.local.env").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	examples, _ := FindExamples(root, nil, nil)
	var out bytes.Buffer
	if _, err := Fill(FillOptions{Root: root, Examples: examples, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "git tracks this file") {
		t.Errorf("output: %s", out.String())
	}
	if read(t, filepath.Join(root, "environments/web/secrets.local.env")) != "B=1\n" {
		t.Error("tracked file was written")
	}
}

func TestCheck(t *testing.T) {
	root := project(t, map[string]string{
		"environments/web/secrets.local.env.example": "A_TOKEN=\nB_KEY=\nC= # optional\nD=\n",
		"environments/web/secrets.local.env":         "A_TOKEN=CHANGEME_A_TOKEN\nD=\n",
	})
	examples, _ := FindExamples(root, nil, nil)
	s, err := Check(root, examples[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Missing) != 1 || s.Missing[0].Name != "B_KEY" {
		t.Errorf("missing %v", s.Missing)
	}
	if want := []string{"A_TOKEN", "D"}; !reflect.DeepEqual(s.Placeholders, want) {
		t.Errorf("placeholders %v", s.Placeholders)
	}
}

func TestRelated(t *testing.T) {
	ph := []Placeholder{
		{"NPM_TOKEN", "environments/web/secrets.local.env"},
		{"SIGNING_KEY", "environments/web/secrets.local.env"},
		{"PORT_NAME", "environments/web/secrets.local.env"},
	}
	pnpm := " ERR_PNPM_FETCH_404  GET https://npm.pkg.github.com/@acme%2Fui: Not Found - 404\nNo authorization header was set for the request.\n"
	got := Related(ph, pnpm)
	if len(got) != 2 || got[0].Key != "NPM_TOKEN" || got[1].Key != "SIGNING_KEY" {
		t.Errorf("Related = %v", got)
	}
	if got := Related(ph, "KeyError: SIGNING_KEY is not set"); len(got) != 1 || got[0].Key != "SIGNING_KEY" {
		t.Errorf("named: %v", got)
	}
	if got := Related(ph, "SyntaxError: unexpected token"); len(got) != 0 {
		t.Errorf("unrelated: %v", got)
	}
	hints := Hints("web", Related(ph, "NPM_TOKEN rejected"))
	if want := []string{"NPM_TOKEN in environments/web/secrets.local.env is a placeholder, which may be why this failed; set it with `neptuno secrets web` or edit the file"}; !reflect.DeepEqual(hints, want) {
		t.Errorf("Hints = %q", hints)
	}
}

func TestInit(t *testing.T) {
	root := project(t, map[string]string{
		"environments/api/secrets.local.env": "# Personal values for secrets.local.env, written by neptuno from secrets.local.env.example.\n" +
			"# Who to ask.\nGH_TOKEN=ghp_real\nAPI_URL=http://api.localhost\n# placeholder: set this before using api\nLICENSE=CHANGEME_LICENSE\nHOST=CHANGEME_HOST\n",
		"environments/web/secrets.local.env":         "NPM_TOKEN=x\n",
		"environments/web/secrets.local.env.example": "NPM_TOKEN=\n",
	})
	var out bytes.Buffer
	if err := Init(InitOptions{Root: root, Out: &out}); err == nil {
		t.Fatal("Init without a terminal or --yes did not refuse")
	}
	err := Init(InitOptions{Root: root, Yes: true, Describe: map[string]string{"LICENSE": "The license key"}, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(root, "environments/api/secrets.local.env.example"))
	want := "# Who to ask.\nGH_TOKEN=\nAPI_URL=http://api.localhost\n# The license key\nLICENSE=\nHOST=\n"
	if got != want {
		t.Errorf("example:\n%s\nwant:\n%s", got, want)
	}
	if read(t, filepath.Join(root, "environments/web/secrets.local.env.example")) != "NPM_TOKEN=\n" {
		t.Error("an existing example was overwritten")
	}
	if strings.Contains(out.String(), "ghp_real") {
		t.Errorf("output shows a value: %s", out.String())
	}
}

func TestNormalizeValue(t *testing.T) {
	if got := NormalizeValue(`-----BEGIN KEY-----\nabc\n-----END KEY-----`); got != "-----BEGIN KEY-----\nabc\n-----END KEY-----\n" {
		t.Errorf("escaped PEM: %q", got)
	}
	if got := NormalizeValue(" tok\r\n"); got != "tok" {
		t.Errorf("token: %q", got)
	}
}
