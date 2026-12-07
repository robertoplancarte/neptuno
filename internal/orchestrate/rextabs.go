package orchestrate

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// WatchRexProcTabs makes the processes' minimized layers in each repo's
// Rex window work like tabs: when one is opened, it minimizes the others
// of that window that were open. Rex sends a session_view_changed event
// whenever a layer is opened or minimized, so it reads the session's view again on each, coalescing
// bursts. It runs until ctx is done, starting `rex events` again if it
// ends, and does nothing outside Rex.
func (o *Orchestrator) WatchRexProcTabs(ctx context.Context) {
	r, ok := o.Mux().(rexMux)
	if !ok || o.Runner.LookPath("rex") != nil {
		return
	}
	var prev map[string]string
	check := func() {
		out, err := o.Runner.Output(o.Project.Root, "rex", "api", "call", "-s", r.session(), "session.view", "{}")
		if err != nil {
			return
		}
		var view any
		if json.Unmarshal([]byte(out), &view) != nil {
			return
		}
		var minimize []string
		minimize, prev = procTabsToMinimize(view, prev)
		for _, layer := range minimize {
			_ = r.setLayerState(layer, "minimized")
		}
	}
	for ctx.Err() == nil {
		events := make(chan struct{}, 1)
		cmd := exec.CommandContext(ctx, "rex", "events", "-s", r.session())
		cmd.Dir = o.Project.Root
		stdout, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			done := make(chan struct{})
			go func() {
				defer close(done)
				sc := bufio.NewScanner(stdout)
				sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
				for sc.Scan() {
					// Only view changes matter, not the clients that
					// connect, such as this watcher's own rex api calls.
					if !strings.Contains(sc.Text(), "session_view_changed") {
						continue
					}
					select {
					case events <- struct{}{}:
					default:
					}
				}
			}()
			check()
		loop:
			for {
				select {
				case <-ctx.Done():
					break loop
				case <-done:
					break loop
				case <-events:
					time.Sleep(rexTabsSettle)
					check()
				}
			}
			_ = cmd.Wait()
		}
		select {
		case <-ctx.Done():
		case <-time.After(rexEventsRetry):
		}
	}
}

// rexTabsSettle lets a burst of Rex events settle before reading the
// view; rexEventsRetry spaces out starts of `rex events`.
var (
	rexTabsSettle  = 50 * time.Millisecond
	rexEventsRetry = 5 * time.Second
)

// rexLayer is a process layer of a repo's window: a floating layer whose
// blocks are all labelled <window>/<process>.
type rexLayer struct {
	id, window, state string
}

// procTabsToMinimize returns the process layers to minimize in Rex's
// session view, given each layer's state at the last look, and the states
// now. In a window where more than one process layer is open and one of
// them was just opened, every other open one is minimized.
func procTabsToMinimize(view any, prev map[string]string) ([]string, map[string]string) {
	layers := procLayers(view)
	next := map[string]string{}
	open := map[string][]rexLayer{}
	for _, l := range layers {
		next[l.id] = l.state
		if l.state != "minimized" {
			open[l.window] = append(open[l.window], l)
		}
	}
	var out []string
	for _, ls := range open {
		if len(ls) < 2 {
			continue
		}
		keep := ""
		for _, l := range ls {
			if prev[l.id] == "minimized" {
				keep = l.id
			}
		}
		if keep == "" {
			continue
		}
		for _, l := range ls {
			if l.id != keep {
				out = append(out, l.id)
				next[l.id] = "minimized"
			}
		}
	}
	sort.Strings(out)
	return out, next
}

// procLayers finds the process layers of every window in v, however the
// view nests them.
func procLayers(v any) []rexLayer {
	var out []rexLayer
	switch v := v.(type) {
	case map[string]any:
		if layers, ok := v["layers"].([]any); ok {
			window, _ := v["label"].(string)
			for _, l := range layers {
				if l, ok := procLayer(window, l); ok {
					out = append(out, l)
				}
			}
			return out
		}
		for _, child := range v {
			out = append(out, procLayers(child)...)
		}
	case []any:
		for _, child := range v {
			out = append(out, procLayers(child)...)
		}
	}
	return out
}

func procLayer(window string, v any) (rexLayer, bool) {
	m, ok := v.(map[string]any)
	if !ok || window == "" || m["kind"] != "floating" {
		return rexLayer{}, false
	}
	id, _ := m["layer_id"].(string)
	blocks, _ := m["blocks"].([]any)
	if id == "" || len(blocks) == 0 {
		return rexLayer{}, false
	}
	for _, b := range blocks {
		b, _ := b.(map[string]any)
		label, _ := b["label"].(string)
		if !strings.HasPrefix(label, window+"/") {
			return rexLayer{}, false
		}
	}
	state, _ := m["state"].(string)
	if state == "" {
		state = "normal"
	}
	return rexLayer{id: id, window: window, state: state}, true
}
