package orchestrate

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

const minimizeLayer1 = `rex api call -s neptuno-acme session.set_layer_state {"layer_id":"layer:1","state":"minimized"}`

func TestRexStart(t *testing.T) {
	o, f := rexSetup(t)
	f.missing = map[string]bool{"claude": true}
	f.nos = map[string]bool{"rex session inspect neptuno-acme": true, "rex window inspect -s neptuno-acme neptuno": true}
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Start("api", "r1", entries); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	want := []string{
		"rex new neptuno-acme -c " + root + " --window neptuno -- sh -c /bin/neptuno dashboard",
		"rex window new api -s neptuno-acme -c " + o.Project.Path("repos", "api") + " --focus=false",
		"rex block rename -s neptuno-acme -w api api",
		"rex api call -s neptuno-acme session.new_layer " + layerParams(t, root, "web", "bin/web", "r1"),
		minimizeLayer1,
		"rex api call -s neptuno-acme session.new_layer " + layerParams(t, root, "css", "bin/css", "r1"),
		minimizeLayer1,
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

// layerParams is what session.new_layer gets for a process of api.
func layerParams(t *testing.T, root, name, command, run string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"window_id": "window:api",
		"bounds":    procLayerBounds,
		"focus":     false,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"label":  "api/" + name,
			"options": map[string]any{
				"command": []string{"/bin/neptuno", "proc-run", "--root", root, "--repo", "api", "--name", name, "--run", run, "--", command},
				"cwd":     root,
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRexStartWithoutLayers(t *testing.T) {
	o, f := rexSetup(t)
	f.rexFails = map[string]bool{"session.new_layer": true}
	var log strings.Builder
	o.Log = &log
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Start("api", "r1", entries); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	proc := func(name, command string) string {
		return "-- /bin/neptuno proc-run --root " + root + " --repo api --name " + name + " --run r1 -- " + command
	}
	got := f.cmds[len(f.cmds)-2:]
	want := []string{
		"rex split -s neptuno-acme -w api --split right --focus=false --label api/web -c " + root + " " + proc("web", "bin/web"),
		"rex split -s neptuno-acme -b api/web --split below --focus=false --label api/css -c " + root + " " + proc("css", "bin/css"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(log.String(), "did not start api's processes minimized") {
		t.Errorf("log: %s", log.String())
	}
}

func TestRexRestartAddsLayer(t *testing.T) {
	o, f := rexSetup(t)
	root := o.Project.Root
	if err := os.MkdirAll(procDir(root, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeProcState(ProcRunOptions{Root: root, Repo: "api", Name: "web"}, ProcState{Name: "web", Wrapper: os.Getpid(), Status: ProcExited}); err != nil {
		t.Fatal(err)
	}
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Restart("api", "r2", entries); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"rex api call -s neptuno-acme session.new_layer " + layerParams(t, root, "css", "bin/css", "r2"),
		minimizeLayer1,
	}
	if len(f.cmds) < 2 || !reflect.DeepEqual(f.cmds[len(f.cmds)-2:], want) {
		t.Errorf("commands:\n%s\nwant last:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

func TestProcTabsToMinimize(t *testing.T) {
	layer := func(id, state string, labels ...string) map[string]any {
		var blocks []any
		for _, l := range labels {
			blocks = append(blocks, map[string]any{"label": l})
		}
		return map[string]any{"layer_id": id, "kind": "floating", "state": state, "blocks": blocks}
	}
	view := func(api, web []any) any {
		return map[string]any{"windows": []any{
			map[string]any{"label": "api", "layers": api},
			map[string]any{"label": "web", "layers": web},
		}}
	}
	tiled := map[string]any{"layer_id": "t", "kind": "tiled", "blocks": []any{map[string]any{"label": "api"}}}

	got, prev := procTabsToMinimize(view(
		[]any{tiled, layer("a", "normal", "api/a"), layer("b", "minimized", "api/b"), layer("c", "minimized", "api/c")},
		[]any{layer("w", "normal", "web/w"), layer("x", "minimized", "web/x")},
	), nil)
	if len(got) != 0 {
		t.Fatalf("first look minimized %v", got)
	}
	// b and x are opened: a goes, and so does web's w. A layer that
	// isn't a process's is left alone.
	got, prev = procTabsToMinimize(view(
		[]any{tiled, layer("a", "normal", "api/a"), layer("b", "", "api/b"), layer("c", "minimized", "api/c")},
		[]any{layer("w", "normal", "web/w"), layer("x", "normal", "web/x"), layer("o", "normal", "other")},
	), prev)
	if !reflect.DeepEqual(got, []string{"a", "w"}) {
		t.Errorf("minimize %v", got)
	}
	if prev["a"] != "minimized" || prev["b"] != "normal" {
		t.Errorf("states %v", prev)
	}
	// Two open with neither just opened: leave them.
	got, _ = procTabsToMinimize(view(
		[]any{layer("a", "normal", "api/a"), layer("b", "normal", "api/b")}, nil,
	), map[string]string{"a": "normal", "b": "normal"})
	if len(got) != 0 {
		t.Errorf("minimize %v", got)
	}
}
