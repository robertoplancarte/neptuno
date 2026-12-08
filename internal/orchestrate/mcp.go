package orchestrate

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
	"github.com/robertoplancarte/neptuno/internal/state"
)

// MCPServers lists the MCP servers the repos declare in neptuno.yml, with
// their URLs, and any problems finding them.
func (o *Orchestrator) MCPServers() ([]mcp.Server, []string) {
	sites, published := o.proxySites(o.composeContainers())
	return mcp.Servers(o.Project, sites, published)
}

// SyncMCP writes the declared MCP servers into the project's .mcp.json, for
// Claude on the host started in the project folder, and runs SyncClaude.
func (o *Orchestrator) SyncMCP() ([]mcp.Server, error) {
	p := o.Project
	servers, warnings := o.MCPServers()
	for _, w := range warnings {
		fmt.Fprintln(o.Log, "warning: "+w)
	}
	st, err := state.Load(p.Root)
	if err != nil {
		return servers, err
	}
	wrote, changed, err := mcp.WriteProject(p.Root, servers, st.MCPServers)
	if err != nil {
		return servers, err
	}
	if changed {
		fmt.Fprintf(o.Log, "Updated %s with %d MCP server(s) for Claude in the project folder\n", mcp.ProjectFile, len(wrote))
	}
	if !slices.Equal(wrote, st.MCPServers) {
		st.MCPServers = wrote
		if err := state.Save(p.Root, st); err != nil {
			return servers, err
		}
	}
	_, err = o.SyncClaude()
	return servers, err
}

// SyncClaude gives every repo a subagent in .claude/agents that knows the
// skills and agents the repo ships in repos/<repo>/.claude, and a wrapper in
// .claude/commands/<repo>-<cmd>.md for each of the repo's own slash
// commands, which hands the command to that subagent. It removes wrappers
// whose command is gone, and leaves alone any file someone edited. It
// reports whether it changed any file.
func (o *Orchestrator) SyncClaude() (bool, error) {
	p := o.Project
	agents, err := scaffold.WriteRepoAgents(p.Root, o.repoAgents())
	for _, a := range agents {
		fmt.Fprintf(o.Log, "Wrote %s, the subagent that works in %s\n", a, strings.TrimSuffix(filepath.Base(a), ".md"))
	}
	if err != nil {
		return len(agents) > 0, err
	}
	res, err := scaffold.WriteRepoCommands(p.Root, p.Repos)
	for _, w := range res.Warnings {
		fmt.Fprintln(o.Log, "warning: "+w)
	}
	for _, c := range res.Wrote {
		fmt.Fprintf(o.Log, "Wrote %s, /%s for Claude in the project folder\n", c, strings.TrimSuffix(filepath.Base(c), ".md"))
	}
	for _, c := range res.Removed {
		fmt.Fprintf(o.Log, "Removed %s: its command is gone\n", c)
	}
	return len(agents)+len(res.Wrote)+len(res.Removed) > 0, err
}

// MCPSummary is where the project's MCP servers are set up, for the
// dashboard.
type MCPSummary struct {
	// Servers is how many the repos declare.
	Servers int
	// ProjectFileCurrent is true when .mcp.json has every one of them at
	// its current URL.
	ProjectFileCurrent bool
	// Desktop is true when Claude desktop's config runs `neptuno mcp serve`
	// for this project.
	Desktop bool
}

// MCPSummary reports how far the project's MCP servers are set up.
func (o *Orchestrator) MCPSummary() MCPSummary {
	servers, _ := o.MCPServers()
	sum := MCPSummary{Servers: len(servers)}
	sum.ProjectFileCurrent = mcp.ProjectFileCurrent(o.Project.Root, servers)
	if path, err := mcp.DesktopConfigPath(); err == nil {
		e, _ := mcp.ReadDesktop(path, mcp.DesktopName(o.Project.Name))
		sum.Desktop = e != nil
	}
	return sum
}

// repoAgents describes each repo for its subagent.
func (o *Orchestrator) repoAgents() []scaffold.RepoAgent {
	p := o.Project
	var out []scaffold.RepoAgent
	for _, r := range p.Repos {
		a := scaffold.RepoAgent{Project: p.Name, Name: r, Host: p.RunMode(r) == project.RunHost}
		if !a.Host {
			a.Workdir = o.repoMount(r)
		}
		out = append(out, a)
	}
	return out
}
