// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// A launch permits what its process was started with: its folder in a mode, the MCP
// servers assigned to it, the tools of its program and the paths its confinement adds.
// publishLaunchReach publishes the ones that name a resource; an observed access is
// judged here, by the same terms and while they hold, so the access map can tell a
// session at work from one that reached somewhere nobody gave it.

// SessionMCPTool is what one tool name of the session MCP endpoint stands for: the
// server an administrator configured, its transport ("stdio" or "http"), and the
// server's own name for the tool.
type SessionMCPTool struct {
	Server    string
	Transport string
	Name      string
	// Assigned says the server reaches this session now.
	Assigned bool
}

// SessionMCPToolNamer is the optional half of SessionMCPLaunchSource that reads an
// aggregated tool name back. found is false for a name that is no server's tool.
type SessionMCPToolNamer interface {
	SessionMCPTool(ctx context.Context, tenant model.TenantID, runRef, alias string) (tool SessionMCPTool, found bool, err error)
}

// sessionToolAlias is the name the session MCP endpoint gives a configured server's tool
// (mcp_<server id>_<tool>).
var sessionToolAlias = regexp.MustCompile(`^mcp_[0-9a-f]{32}_[A-Za-z0-9_.-]+$`)

const (
	resourceKindFile    = "file"
	resourceKindMCPTool = "mcp.tool"
	resourceKindURL     = "http.url"
)

// attributeSessionEdge completes an edge a managed session's own process produced: an
// aggregated MCP tool gets its server's name and its own, and the labels say which launch
// grant covers the access. Whatever the caller put in those labels is dropped.
func (m *Module) attributeSessionEdge(ctx context.Context, lr *liveRun, v sdkmodel.EdgeObservation) sdkmodel.EdgeObservation {
	labels := make(map[string]string, len(v.Labels)+2)
	for k, value := range v.Labels {
		switch k {
		case event.SessionCoreIDLabel, event.SessionGrantLabel, event.MCPTransportLabel:
		default:
			labels[k] = value
		}
	}
	v.Labels = labels
	grant := ""
	if v.ResourceKind == resourceKindMCPTool {
		grant = m.sessionMCPGrant(ctx, lr, &v)
	} else {
		grant = launchGrantOf(lr.companion, v.ResourceKind, v.ResourceRef, v.Mode)
	}
	if grant != "" {
		labels[event.SessionGrantLabel] = grant
	}
	return v
}

// sessionMCPGrant judges an MCP tool call and, for a tool of the session's one MCP
// endpoint, names what is behind it.
func (m *Module) sessionMCPGrant(ctx context.Context, lr *liveRun, v *sdkmodel.EdgeObservation) string {
	server, tool := mcpServerAndTool(v.ResourceRef)
	if server != sessionMCPServerName {
		// Another server's tool goes by any name, one of the endpoint's included.
		if slices.Contains(lr.companion.SessionMCPReach, server) {
			return event.SessionGrantMCPServer + server
		}
		return "" // a server the launch did not assign
	}
	if !sessionToolAlias.MatchString(tool) {
		if tool == "" {
			return ""
		}
		return event.SessionGrantLaunch // the engine's own session tools
	}
	namer, ok := m.rt.SessionMCP.(SessionMCPToolNamer)
	if !ok {
		return ""
	}
	named, found, err := namer.SessionMCPTool(ctx, lr.tenant, lr.runRef, tool)
	if err != nil {
		m.warnf("session MCP tool could not be named", "run_ref", lr.runRef, "err", redactErr(err))
		return event.SessionGrantUndecided
	}
	if !found {
		return ""
	}
	v.ResourceRef, v.ToolRef = named.Server+"/"+named.Name, named.Name
	if named.Transport != "" {
		v.Labels[event.MCPTransportLabel] = named.Transport
	}
	if !named.Assigned {
		return ""
	}
	return event.SessionGrantMCPServer + named.Server
}

// mcpServerAndTool splits an MCP tool's reference: "server/tool", or the whole
// "mcp__server__tool" some programs keep.
func mcpServerAndTool(ref string) (server, tool string) {
	if name, ok := strings.CutPrefix(ref, "mcp__"); ok {
		server, tool, _ = strings.Cut(name, "__")
		return server, tool
	}
	server, tool, _ = strings.Cut(ref, "/")
	return server, tool
}

// launchGrantOf is the launch grant an observed access falls under, one of the
// event.SessionGrant values, or "" when none covers it.
func launchGrantOf(spec LaunchSpec, kind, ref string, mode sdkmodel.AccessMode) string {
	switch kind {
	case resourceKindFile:
		return launchPathGrant(spec, ref, mode)
	case resourceKindURL:
		return launchNetworkGrant(spec, ref)
	case "shell", "web.search", "agent.task", "claude.skill":
		// What a shell command touches is the confinement's to bound, not its name's.
		return event.SessionGrantLaunch
	case resourceKindMCPTool:
		return ""
	}
	if strings.HasSuffix(kind, ".tool") { // claude.tool and its siblings: the program's own
		return event.SessionGrantLaunch
	}
	return ""
}

// launchNetworkGrant judges a web address by the launch's network, as
// launchReachesBeyondProvider reads it: a session held to no host may reach any, one held
// to some hosts only those, and the engine's own hook endpoints are not the network.
func launchNetworkGrant(spec LaunchSpec, ref string) string {
	p := spec.NetworkPolicy
	if p == nil || p.OwnNetwork || p.Open {
		return event.SessionGrantLaunch
	}
	to, err := url.Parse(ref)
	if err != nil || to.Hostname() == "" {
		return ""
	}
	hosts := slices.Concat(p.Providers, p.PublicProviders, p.Tunnels, p.Granted)
	for _, door := range p.Secrets {
		hosts = append(hosts, door.Address)
	}
	for _, raw := range hosts {
		if u, err := url.Parse(raw); err == nil && strings.EqualFold(u.Hostname(), to.Hostname()) {
			return event.SessionGrantLaunch
		}
	}
	return ""
}

// launchFolder is the folder a launch started its session in, as the process names it.
func launchFolder(spec LaunchSpec) string {
	if spec.Workspace != nil && spec.Workspace.ContainerTarget != "" {
		return spec.Workspace.ContainerTarget
	}
	return spec.Dir
}

// launchFolderMode is what the final policy lets the session do in its folder, "" when
// nothing confines the launch. Sealed and no-delete grants count.
func launchFolderMode(spec LaunchSpec) sdkmodel.AccessMode {
	switch {
	case spec.Dir == "":
		return ""
	case spec.Workspace != nil && spec.Workspace.ReadOnly:
		return sdkmodel.ModeRead
	case spec.Workspace != nil:
		return sdkmodel.ModeReadWrite
	case spec.Confinement == nil:
		return ""
	case slices.Contains(spec.Confinement.Sealed, spec.Dir):
		return sdkmodel.ModeRead
	case slices.Contains(spec.Confinement.ReadWrite, spec.Dir), slices.Contains(spec.ConfinementNoDelete, spec.Dir):
		return sdkmodel.ModeReadWrite
	case slices.Contains(spec.Confinement.ReadOnly, spec.Dir):
		return sdkmodel.ModeRead
	}
	return ""
}

func launchPathGrant(spec LaunchSpec, ref string, mode sdkmodel.AccessMode) string {
	folder := launchFolder(spec)
	path := ref
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		for _, v := range spec.Env {
			if v.Name == "HOME" {
				path = v.Value + rest
			}
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(folder, path)
	}
	path = filepath.Clean(path)
	// A link inside the folder leads where it leads. Only a path of this host can be
	// followed: a container's and another node's are judged as they are written.
	here := spec.RunOn == "" && spec.Workspace == nil
	if here {
		path = followLinks(path)
	}
	in := func(roots ...string) bool {
		return slices.ContainsFunc(roots, func(root string) bool {
			if root == "" {
				return false
			}
			if root = filepath.Clean(root); path == root || liesIn(path, root) {
				return true
			}
			if !here {
				return false
			}
			root = followLinks(root)
			return path == root || liesIn(path, root)
		})
	}

	var policy = struct{ readWrite, readOnly, protect []string }{}
	if c := spec.Confinement; c != nil {
		policy.readWrite = append(slices.Clone(c.ReadWrite), spec.ConfinementNoDelete...)
		policy.readOnly = append(slices.Clone(c.ReadOnly), c.Sealed...)
		policy.protect = append(slices.Clone(c.Protect), spec.ConfinementMounts.Hide...)
	}
	for _, bind := range spec.Binds {
		if bind.ReadOnly {
			policy.readOnly = append(policy.readOnly, bind.Target)
		} else {
			policy.readWrite = append(policy.readWrite, bind.Target)
		}
	}
	if spec.Confinement != nil || spec.Workspace != nil {
		// A confined child has a /tmp and a /var/tmp of its own, or no right to the host's.
		policy.readWrite = append(policy.readWrite, "/tmp", "/var/tmp")
	}
	hidden := slices.ContainsFunc(spec.ConfinementMounts.Isolate, func(d confine.DirIsolate) bool {
		return in(d.Root) && !in(d.Keep)
	})
	if hidden || in(policy.protect...) {
		return ""
	}
	fixed := in(spec.ConfinementMounts.ReadOnly...) || in(spec.ConfinementMounts.ReadOnlyFiles...)
	if c := spec.Confinement; c != nil {
		fixed = fixed || in(c.Sealed...)
	}
	// decide answers for a path some term holds, writable or not.
	decide := func(grant string, writable bool) string {
		switch {
		case writable && !fixed, mode == sdkmodel.ModeRead:
			return grant
		case mode == sdkmodel.ModeWrite, mode == sdkmodel.ModeReadWrite:
			return ""
		}
		return event.SessionGrantUndecided // the tool did not say whether it wrote
	}
	switch {
	case in(folder) || spec.Workspace != nil && in(spec.Workspace.HostPath):
		// Without a confinement the session works in its folder as its user may.
		return decide(event.SessionGrantFolder, launchFolderMode(spec) != sdkmodel.ModeRead)
	case in(policy.readWrite...):
		return decide(event.SessionGrantLaunch, true)
	case in(policy.readOnly...):
		return decide(event.SessionGrantLaunch, false)
	case spec.RunOn != "" && spec.WorkspaceDirOwned:
		return event.SessionGrantUndecided // that node made the folder under a path of its own
	}
	return ""
}

// followLinks is path with every link on it followed as far as it exists: a file about to
// be made keeps its name under the directory it will really be in. A path that cannot be
// read stays as written from there on.
func followLinks(path string) string {
	for range 40 { // the kernel's own limit of links on a path
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return resolved
		}
		dir, rest := path, ""
		for {
			if target, err := os.Readlink(dir); err == nil { // a link to nothing yet
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(dir), target)
				}
				path = filepath.Join(target, rest)
				break
			}
			if resolved, err := filepath.EvalSymlinks(dir); err == nil {
				return filepath.Join(resolved, rest)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return path
			}
			dir, rest = parent, filepath.Join(filepath.Base(dir), rest)
		}
	}
	return path
}
