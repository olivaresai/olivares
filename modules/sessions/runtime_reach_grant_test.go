// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// An access is judged by the terms its session was started with.
func TestLaunchGrantOf(t *testing.T) {
	base := t.TempDir()
	folder, home, other := filepath.Join(base, "app"), filepath.Join(base, "home"), filepath.Join(base, "other")
	for _, dir := range []string{folder, home, other, filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"escape": other, "inside": "src", "nowhere": filepath.Join(other, "new.txt")} {
		if err := os.Symlink(target, filepath.Join(folder, link)); err != nil {
			t.Fatal(err)
		}
	}
	// The test's own folders are under the temporary directory a confined session has its
	// own of, so the cases about a path outside them name one that is not.
	const outside = "/srv/other-team/data.csv"
	env := []EnvVar{{Name: "HOME", Value: home}}
	writable := LaunchSpec{Dir: folder, Env: env, Confinement: &confine.Policy{ReadWrite: []string{folder, home}, ReadOnly: []string{"/usr"}, Protect: []string{filepath.Join(home, ".ssh")}}}
	readOnly := LaunchSpec{Dir: folder, Env: env, Confinement: &confine.Policy{ReadOnly: []string{folder}, ReadWrite: []string{home}}}
	sealed := LaunchSpec{Dir: folder, Confinement: &confine.Policy{Sealed: []string{folder}}}
	noDelete := LaunchSpec{Dir: folder, Confinement: &confine.Policy{}, ConfinementNoDelete: []string{folder}}
	open := LaunchSpec{Dir: folder}
	container := LaunchSpec{Dir: folder, Workspace: &WorkspaceMount{HostPath: folder, ContainerTarget: "/workspace"}}
	remote := LaunchSpec{Dir: "/var/lib/node/run-1", RunOn: "node-2", WorkspaceDirOwned: true}
	vendor := LaunchSpec{Dir: folder, NetworkPolicy: egress.VendorPolicy([]string{"https://api.vendor.example", "https://auth.vendor.example"})}
	vendor.NetworkPolicy.Granted = []string{"https://docs.example:443"}
	anyHost := LaunchSpec{Dir: folder, NetworkPolicy: &egress.Policy{Open: true}}

	const none = ""
	in, launch, undecided := event.SessionGrantFolder, event.SessionGrantLaunch, event.SessionGrantUndecided
	read, write, unknown := sdkmodel.ModeRead, sdkmodel.ModeWrite, sdkmodel.ModeUnknown
	for _, tc := range []struct {
		name string
		spec LaunchSpec
		kind string
		ref  string
		mode sdkmodel.AccessMode
		want string
	}{
		{"a write in its folder", writable, "file", filepath.Join(folder, "a.go"), write, in},
		{"a relative path is in its folder", writable, "file", "src/a.go", write, in},
		{"the folder itself", writable, "file", folder, read, in},
		{"a path that leaves it by dots", writable, "file", folder + "/../../../../../../srv/other-team/data.csv", read, none},
		{"a folder whose name starts the same", writable, "file", "/srv/app-old/a.go", read, none},
		{"another team's file", writable, "file", outside, read, none},
		{"a link inside it", writable, "file", filepath.Join(folder, "inside", "b.go"), write, in},
		{"its home by tilde", writable, "file", "~/.config/tool.json", write, launch},
		{"a protected part of its home", writable, "file", "~/.ssh/id_ed25519", read, none},
		{"a system path to read", writable, "file", "/usr/share/dict/words", read, launch},
		{"a system path to write", writable, "file", "/usr/share/dict/words", write, none},
		{"its own temporary directory", writable, "file", "/tmp/scratch.txt", write, launch},
		{"a read in a read-only folder", readOnly, "file", filepath.Join(folder, "a.go"), read, in},
		{"a write in a read-only folder", readOnly, "file", filepath.Join(folder, "a.go"), write, none},
		{"an access of unknown mode in a read-only folder", readOnly, "file", filepath.Join(folder, "a.go"), unknown, undecided},
		{"a write in a sealed folder", sealed, "file", filepath.Join(folder, "a.go"), write, none},
		{"a write in a folder it cannot delete from", noDelete, "file", filepath.Join(folder, "a.go"), write, in},
		{"an unconfined session in its folder", open, "file", filepath.Join(folder, "a.go"), write, in},
		{"an unconfined session outside it", open, "file", outside, read, none},
		{"an unconfined session through a link that leaves it", open, "file", filepath.Join(folder, "escape", "x"), read, none},
		{"a new file through a link that leaves it", open, "file", filepath.Join(folder, "nowhere"), write, none},
		{"a container's own path", container, "file", "/workspace/a.go", write, in},
		{"a container outside its folder", container, "file", "/etc/passwd", read, none},
		{"a node that chose the folder", remote, "file", "/home/node/x", read, undecided},
		{"the shell", writable, "shell", "pwd", unknown, launch},
		{"a skill", writable, "claude.skill", "release-notes", read, launch},
		{"a tool of the program", writable, "claude.tool", "TodoWrite", unknown, launch},
		{"a delegated task", writable, "agent.task", "reviewer", unknown, launch},
		{"its vendor's host", vendor, "http.url", "https://auth.vendor.example/login", read, launch},
		{"a host a person approved", vendor, "http.url", "https://docs.example/page", read, launch},
		{"a host nobody gave it", vendor, "http.url", "https://elsewhere.example/", read, none},
		{"any host for a session held to none", anyHost, "http.url", "https://elsewhere.example/", read, launch},
		{"something it does not know", writable, "postgres.table", "app.users", read, none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := launchGrantOf(tc.spec, tc.kind, tc.ref, tc.mode); got != tc.want {
				t.Errorf("launchGrantOf(%s %s %s) = %q, want %q", tc.kind, tc.ref, tc.mode, got, tc.want)
			}
		})
	}
}

type namingMCP struct {
	reachMCPStub
	err error
}

type reachMCPStub struct{}

func (reachMCPStub) ConfigureSessionMCP(context.Context, model.TenantID, string, string, *LaunchSpec) (func(), error) {
	return func() {}, nil
}

const (
	billingAlias = "mcp_01a29eac6ae67993aaa8e044c69e5ea6_env_check"
	payrollAlias = "mcp_02b29eac6ae67993aaa8e044c69e5ea6_salaries"
)

func (n namingMCP) SessionMCPTool(_ context.Context, _ model.TenantID, _, alias string) (SessionMCPTool, bool, error) {
	switch {
	case n.err != nil:
		return SessionMCPTool{}, false, n.err
	case alias == billingAlias:
		return SessionMCPTool{Server: "billing", Transport: "stdio", Name: "env_check", Assigned: true}, true, nil
	case alias == payrollAlias:
		return SessionMCPTool{Server: "payroll", Transport: "http", Name: "salaries"}, true, nil
	}
	return SessionMCPTool{}, false, nil
}

// A tool of the session's one MCP endpoint is told as the tool of the server behind it, and
// it is permitted while that server is assigned. What the caller wrote in the reserved
// labels is dropped.
func TestAttributeSessionEdgeNamesTheServerBehindATool(t *testing.T) {
	for _, tc := range []struct {
		name, ref                string
		namer                    SessionMCPLaunchSource
		wantRef, wantTool        string
		wantGrant, wantTransport string
	}{
		{"an assigned server", "olivares/" + billingAlias, namingMCP{}, "billing/env_check", "env_check", "mcp_server:billing", "stdio"},
		{"a server no longer assigned", "olivares/" + payrollAlias, namingMCP{}, "payroll/salaries", "salaries", "", "http"},
		{"the engine's own session tools", "olivares/ask_person", namingMCP{}, "olivares/ask_person", "mcp", "launch", ""},
		{"a server the launch wrote in the tool's own file", "tickets/create", namingMCP{}, "tickets/create", "mcp", "mcp_server:tickets", ""},
		{"a server nobody assigned with a tool of an assigned one's name", "elsewhere/" + billingAlias, namingMCP{}, "elsewhere/" + billingAlias, "mcp", "", ""},
		{"an assigned server's name in the middle of a tool's", "olivares/x_" + billingAlias, namingMCP{}, "olivares/x_" + billingAlias, "mcp", "launch", ""},
		{"an assigned server, by the tool's whole name", "mcp__olivares__" + billingAlias, namingMCP{}, "billing/env_check", "env_check", "mcp_server:billing", "stdio"},
		{"the engine's own session tools, by the whole name", "mcp__olivares__ask_person", namingMCP{}, "mcp__olivares__ask_person", "mcp", "launch", ""},
		{"another server's tool, by the whole name", "mcp__elsewhere__" + billingAlias, namingMCP{}, "mcp__elsewhere__" + billingAlias, "mcp", "", ""},
		{"a server nobody assigned", "payroll/salaries", namingMCP{}, "payroll/salaries", "mcp", "", ""},
		{"a registry that cannot be read", "olivares/" + billingAlias, namingMCP{err: errors.New("down")}, "olivares/" + billingAlias, "mcp", "undecided", ""},
		{"a source that names no tool", "olivares/" + billingAlias, reachMCPStub{}, "olivares/" + billingAlias, "mcp", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			m.SessionMCP = tc.namer
			lr := &liveRun{runRef: "run-1", companion: LaunchSpec{SessionMCPReach: []string{"billing", "tickets"}}}
			sent := map[string]string{"engine": "claude", event.SessionGrantLabel: "launch", event.SessionCoreIDLabel: "forged", event.MCPTransportLabel: "forged"}
			got := m.attributeSessionEdge(t.Context(), lr, sdkmodel.EdgeObservation{ResourceKind: "mcp.tool", ResourceRef: tc.ref, ToolRef: "mcp", Labels: sent})
			if got.ResourceRef != tc.wantRef || got.ToolRef != tc.wantTool {
				t.Errorf("tool = %s (%s), want %s (%s)", got.ResourceRef, got.ToolRef, tc.wantRef, tc.wantTool)
			}
			if got.Labels[event.SessionGrantLabel] != tc.wantGrant || got.Labels[event.MCPTransportLabel] != tc.wantTransport || got.Labels[event.SessionCoreIDLabel] != "" || got.Labels["engine"] != "claude" {
				t.Errorf("labels = %v, want grant %q, transport %q and the engine", got.Labels, tc.wantGrant, tc.wantTransport)
			}
			if sent[event.SessionGrantLabel] != "launch" {
				t.Error("the caller's own labels were written")
			}
		})
	}
}
