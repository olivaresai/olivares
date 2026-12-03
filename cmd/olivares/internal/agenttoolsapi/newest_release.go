// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"maps"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// NewestReleaseInterval is how long a tool's newest release stays cached before the
// background refresh asks its vendor's release channel again.
const NewestReleaseInterval = 6 * time.Hour

// newestReleaseTimeout bounds one tool's release check; the refresh checks one tool at a time.
const newestReleaseTimeout = 30 * time.Second

// newestRelease is the newest official release of one tool, as its vendor's release
// channel last named it. A failed check keeps the last version it knew and says why.
type newestRelease struct {
	Version   string    `json:"version,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
}

// releaseChannel is the pointer a tool's newest release is read from: the same one the
// console's Update plans (install-details.tsx defaultVersion).
func releaseChannel(driver string) string {
	if driver == "grok" {
		return toolinstall.ChannelStable
	}
	return toolinstall.ChannelLatest
}

// resolveNewestOfficial asks the engine's installer to resolve the tool's release channel,
// exactly as planning an install of it does: it reads the vendor's signed pointer and
// metadata, creates nothing, downloads no artifact and runs nothing.
func (m *Module) resolveNewestOfficial(ctx context.Context, driver string) (string, error) {
	channel := releaseChannel(driver)
	capab, err := m.engine.Capability(driver)
	if err != nil {
		return "", err
	}
	if capab == toolinstall.ProviderCapabilityV1 {
		plan, err := m.engine.Plan(ctx, toolinstall.Request{Driver: driver, Version: channel, Platform: toolinstall.HostPlatform(), DestRoot: m.root})
		if err != nil {
			return "", err
		}
		return plan.Version, nil
	}
	platform, _, err := toolinstall.PlatformV2For(driver, toolinstall.HostPlatform())
	if err != nil {
		return "", err
	}
	plan, err := m.engine.PlanV2(ctx, toolinstall.RequestV2{Driver: driver, Version: channel, Platform: platform, DestRoot: m.root})
	if err != nil {
		return "", err
	}
	return plan.Selection.Version, nil
}

// installedTools are the tools with an installer that this node has: a verified managed
// release, or an executable the session launch resolver finds. Only they are checked.
func (m *Module) installedTools(ctx context.Context) []string {
	have := map[string]bool{}
	if inv, err := m.engine.List(ctx, m.root); err == nil {
		for _, row := range inv.Installed {
			if row.State == toolinstall.StateInstalled {
				have[row.Driver] = true
			}
		}
	}
	programs, _ := m.launchPrograms()
	for driver := range programs {
		have[driver] = true
	}
	var drivers []string
	for _, facts := range driverfacts.All() {
		if have[facts.Key] && facts.Installer != "" {
			drivers = append(drivers, facts.Key)
		}
	}
	return drivers
}

// refreshNewest checks each installed tool's release channel, one at a time and each
// within newestReleaseTimeout, and caches what it learns. Only one refresh runs at once.
func (m *Module) refreshNewest(ctx context.Context) {
	m.newestRefresh.Lock()
	defer m.newestRefresh.Unlock()
	resolve := m.resolveNewest
	if resolve == nil {
		resolve = m.resolveNewestOfficial
	}
	for _, driver := range m.installedTools(ctx) {
		if ctx.Err() != nil {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, newestReleaseTimeout)
		version, err := resolve(checkCtx, driver)
		cancel()
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		entry := m.newest[driver]
		entry.CheckedAt = time.Now().UTC()
		entry.Error = ""
		if err != nil {
			entry.Error = err.Error()
		} else {
			entry.Version = version
		}
		if m.newest == nil {
			m.newest = map[string]newestRelease{}
		}
		m.newest[driver] = entry
		m.mu.Unlock()
	}
}

// newestReleases is what the inventory read reports: the cache, never a check.
func (m *Module) newestReleases() map[string]newestRelease {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]newestRelease, len(m.newest))
	maps.Copy(out, m.newest)
	return out
}

// StartNewestReleaseRefresh checks the installed tools' release channels now and then
// every interval, in the background, until the module closes. Reading the inventory
// never checks: it answers from what this refresh cached («Reading changes nothing»).
func (m *Module) StartNewestReleaseRefresh(interval time.Duration) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.refreshNewest(m.ctx)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-t.C:
				m.refreshNewest(m.ctx)
			}
		}
	}()
}
