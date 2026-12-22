package orchestrate

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/state"
)

// composeUps are the docker compose up commands f ran.
func composeUps(f *fakeRunner) []string {
	return slices.DeleteFunc(slices.Clone(f.cmds), func(c string) bool { return !strings.HasPrefix(c, "docker compose up") })
}

func TestUpLeavesOutDependencies(t *testing.T) {
	t.Setenv("TMUX", "")
	tests := []struct {
		name string
		opts UpOptions
		want string
	}{
		{"without", UpOptions{Without: []string{"api"}}, "docker compose up --detach --no-deps valkey web"},
		{"no deps", UpOptions{NoDeps: true}, "docker compose up --detach --no-deps web"},
		{"all", UpOptions{}, "docker compose up --detach postgres api valkey web"},
	}
	for _, tt := range tests {
		o, f := setup(t)
		var log strings.Builder
		o.Log = &log
		tt.opts.Selected, tt.opts.Detach = []string{"web"}, true
		if err := o.Up(tt.opts); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := composeUps(f); !reflect.DeepEqual(got, []string{tt.want}) {
			t.Errorf("%s ran %q, want %q", tt.name, got, tt.want)
		}
		if said := strings.Contains(log.String(), "Leaving out dependencies: "); said != (tt.name != "all") {
			t.Errorf("%s log:\n%s", tt.name, log.String())
		}
	}
}

// A repo's env can say it needs less, for up and for what the dashboard
// shows.
func TestUpUsesTheEnvsDependencies(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	deps := []string{"valkey"}
	o.Project.Config.Repos["web"] = project.RepoConfig{Envs: map[string]project.RepoEnvConfig{"integration": {DependsOn: &deps}}}
	if err := state.Save(o.Project.Root, state.State{RepoEnv: map[string]string{"web": "integration"}}); err != nil {
		t.Fatal(err)
	}
	if err := o.Up(UpOptions{Selected: []string{"web"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	if got, want := composeUps(f), []string{"docker compose up --detach --no-deps valkey web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	for _, s := range o.Status() {
		if s.Name == "web" && !reflect.DeepEqual(s.DependsOn, deps) {
			t.Errorf("status shows web depends on %v, want %v", s.DependsOn, deps)
		}
	}
}

func TestPlanChecksWithout(t *testing.T) {
	o, _ := setup(t)
	for without, want := range map[string]string{"web": "both named to start and left out", "docs": "web doesn't depend on it", "typo": "web doesn't depend on it"} {
		if _, err := o.Plan(UpOptions{Selected: []string{"web"}, Without: []string{without}}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("without %s: %v, want %q", without, err, want)
		}
	}
}

// withProxy gives the project a proxy with a site for api only.
func withProxy(t *testing.T, o *Orchestrator) {
	t.Helper()
	o.Project.Services["proxy"] = project.Service{Name: "proxy"}
	if err := os.WriteFile(o.Project.Path("Caddyfile"), []byte("http://api.localhost {\n\treverse_proxy api:3000\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpStartsTheProxyForSites(t *testing.T) {
	t.Setenv("TMUX", "")
	const proxyUp = "docker compose up --detach --no-deps proxy"
	tests := []struct {
		name string
		opts UpOptions
		want []string
	}{
		{"repo with a site", UpOptions{Selected: []string{"api"}}, []string{"docker compose up --detach postgres api", proxyUp}},
		{"no deps", UpOptions{Selected: []string{"api"}, NoDeps: true}, []string{"docker compose up --detach --no-deps api", proxyUp}},
		{"left out", UpOptions{Selected: []string{"api"}, Without: []string{"proxy"}}, []string{"docker compose up --detach postgres api"}},
		{"service", UpOptions{Selected: []string{"postgres"}}, []string{"docker compose up --detach postgres"}},
		{"repo without a site", UpOptions{Selected: []string{"web"}, NoDeps: true}, []string{"docker compose up --detach --no-deps web"}},
		{"named", UpOptions{Selected: []string{"api", "proxy"}}, []string{"docker compose up --detach postgres api proxy"}},
	}
	for _, tt := range tests {
		o, f := setup(t)
		withProxy(t, o)
		tt.opts.Detach = true
		if err := o.Up(tt.opts); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := composeUps(f); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s ran %q, want %q", tt.name, got, tt.want)
		}
	}
}

// proxyFails is a runner whose proxy can't start, as when port 80 is taken.
type proxyFails struct{ *fakeRunner }

func (r proxyFails) Run(dir, name string, args ...string) error {
	if args[len(args)-1] == "proxy" {
		return errors.New("port is already allocated")
	}
	return r.fakeRunner.Run(dir, name, args...)
}

func TestUpGoesOnWithoutTheProxy(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	withProxy(t, o)
	o.Runner = proxyFails{f}
	var log strings.Builder
	o.Log = &log
	if err := o.Up(UpOptions{Selected: []string{"api"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "warning: the proxy didn't start") {
		t.Errorf("no warning:\n%s", log.String())
	}
	if want := []string{"stop api", "start api web,worker"}; !reflect.DeepEqual(fakeSup(o).calls, want) {
		t.Errorf("api's processes: %q, want %q", fakeSup(o).calls, want)
	}
}
