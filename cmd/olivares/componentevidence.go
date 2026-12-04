// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/olivaresai/olivares/cmd/olivares/firstparty"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/release"
)

// The installed evidence layout (scripts/release/installed-evidence/CONTRACT.md): native
// packages, containers and Server install it under /usr/share; an unpacked distribution
// under share/ of its prefix. The installation's trust is provisioned under /etc.
const (
	systemEvidenceRoot = "/usr/share/olivares/evidence/v1"
	installTrustDir    = "/etc/olivares/trust"
)

// wireComponentEvidence gives the supply-chain read (GET /v1/attestation/components) the
// components this installation runs: the engine, the first-party connectors it embeds and
// the session tools installed under dataDir, each opened where it actually runs.
func wireComponentEvidence(srv *api.Server, dataDir, connectorDir string, getenv func(string) string) {
	if srv == nil {
		return
	}
	exe, _ := os.Executable()
	tools := newHostToolObserverForDataDir(dataDir, getenv)
	connectors := &extractedConnectors{dir: connectorDir, paths: map[string]string{}}
	srv.SetComponentEvidence(api.ComponentEvidence{
		EvidenceRoot: evidenceRootFor(exe),
		TrustDir:     installTrustDir,
		Key:          release.EmbeddedKey(),
		Components: func(ctx context.Context) []api.EvidenceComponent {
			out := []api.EvidenceComponent{{
				ID: "olivares", Kind: api.ComponentEngine, Name: "Olivares AI", Version: version,
				Open: openRunningEngine,
			}}
			for _, name := range firstparty.Available() {
				out = append(out, api.EvidenceComponent{ID: name, Kind: api.ComponentConnector, Name: name, Version: version,
					Open: func() (*os.File, error) { return connectors.open(name) }})
			}
			for _, key := range driverfacts.SessionKeys() {
				row := api.EvidenceComponent{ID: key, Kind: api.ComponentTool, Name: key}
				if facts, ok := driverfacts.Lookup(key); ok {
					row.Name = facts.Name
				}
				if tools.rootErr == nil {
					if in, ok, err := toolInstallEngine(ctx).LatestInstalled(ctx, tools.root, key); err == nil && ok {
						row.Version = in.Version
						path := in.Executable
						row.Open = func() (*os.File, error) { return os.Open(path) }
					}
				}
				out = append(out, row)
			}
			return out
		},
	})
}

// evidenceRootFor is /usr/share/olivares/evidence/v1 where it exists, else share/ beside the
// bin/ directory the engine runs from (an unpacked distribution).
func evidenceRootFor(exe string) string {
	if info, err := os.Stat(systemEvidenceRoot); err == nil && info.IsDir() {
		return systemEvidenceRoot
	}
	if exe == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Dir(exe)), "share", "olivares", "evidence", "v1")
}

// openRunningEngine opens the executable this process runs, independently of any path a
// record names: on Linux the kernel's own link to it.
func openRunningEngine() (*os.File, error) {
	if runtime.GOOS == "linux" {
		return os.Open("/proc/self/exe")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return os.Open(exe)
}

// extractedConnectors holds each embedded connector extracted once into the run's private
// connector directory: the per-run file the engine runs holds the same embedded bytes.
type extractedConnectors struct {
	dir   string
	mu    sync.Mutex
	paths map[string]string
}

func (c *extractedConnectors) open(name string) (*os.File, error) {
	c.mu.Lock()
	path, ok := c.paths[name]
	if !ok {
		var err error
		if path, err = firstparty.Extract(c.dir, name); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		c.paths[name] = path
	}
	c.mu.Unlock()
	return os.Open(path)
}
