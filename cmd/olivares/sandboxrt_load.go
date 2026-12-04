// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/runtime/sandboxrt"
)

// This file loads the isolated-execution runtime from the operator-provisioned
// config (OLIVARES_SANDBOX_RUNTIME_CONFIG) and assembles the real sandboxrt
// engine. It mirrors loadDeployExecutorConfig: an absent path yields NO engine
// (the modules keep their honest defaults — the in-proc-mock runner / the offline
// sandbox), while a supplied unreadable/invalid file fails startup. When backends ARE
// configured, the engine is wired even if the host primitive turns out absent: it then
// fails closed per run (ErrNoIsolation), exactly as the deploy executor errors per
// operation when its backend is unreachable — an explicit operator request for
// OS-level isolation is honored or fails LOUDLY, never silently downgraded to the
// synthetic in-proc runner. Operator paths (binaries, rootfs/kernel images) live
// ONLY here, never in the module store.

// sandboxRuntimeConfig is the operator's isolated-runtime provisioning. Each
// backend block is OPTIONAL; only the configured backends are wired (selection by
// policy, never hardcoded). Default names the policy-primary backend.
type sandboxRuntimeConfig struct {
	Default     string         `json:"default,omitempty"`
	GVisor      *gvisorCfgJSON `json:"gvisor,omitempty"`
	Firecracker *fcCfgJSON     `json:"firecracker,omitempty"`
}

type gvisorCfgJSON struct {
	Binary      string `json:"binary"`
	StateRoot   string `json:"state_root"`
	BundleRoot  string `json:"bundle_root"`
	RootfsDir   string `json:"rootfs_dir"`
	HarnessPath string `json:"harness_path"`
	Platform    string `json:"platform"`
	Network     string `json:"network"`
	ProxySocket bool   `json:"proxy_socket,omitempty"`
	TimeoutSecs int    `json:"timeout_seconds"`
}

type fcCfgJSON struct {
	Binary      string `json:"binary"`
	Jailer      string `json:"jailer"`
	ChrootBase  string `json:"chroot_base"`
	KernelImage string `json:"kernel_image"`
	RootfsImage string `json:"rootfs_image"`
	HarnessPath string `json:"harness_path"`
	VcpuCount   int    `json:"vcpu_count"`
	MemSizeMib  int    `json:"mem_size_mib"`
	TimeoutSecs int    `json:"timeout_seconds"`
}

// loadSandboxRuntimeConfig reads OLIVARES_SANDBOX_RUNTIME_CONFIG. A missing path
// is an empty config (no runtime wired; the modules keep safe defaults). A supplied
// path must be readable and contain valid JSON or startup fails closed.
func loadSandboxRuntimeConfig(_ *slog.Logger) (sandboxRuntimeConfig, error) {
	path := osGetenv("OLIVARES_SANDBOX_RUNTIME_CONFIG")
	if path == "" {
		return sandboxRuntimeConfig{}, nil
	}
	var cfg sandboxRuntimeConfig
	if err := loadOperatorJSONConfig("OLIVARES_SANDBOX_RUNTIME_CONFIG", path, &cfg); err != nil {
		return sandboxRuntimeConfig{}, err
	}
	return cfg, nil
}

// newSandboxRuntime builds the sandboxrt engine from config, or nil when NO
// backend is configured (the modules then keep the in-proc-mock runner / offline
// sandbox). Backends are registered in POLICY order: Default first, then the rest
// in declaration order (gVisor, Firecracker).
// dataDir is the engine's resolved data directory: a backend whose operator names no
// instance root keeps its runs under it (sandboxInstanceRoot).
func newSandboxRuntime(cfg sandboxRuntimeConfig, dataDir string, log *slog.Logger) *sandboxrt.Engine {
	type back struct {
		name string
		b    sandboxrt.Backend
	}
	var backs []back
	if cfg.GVisor != nil {
		backs = append(backs, back{name: "gvisor", b: sandboxrt.NewGVisorBackend(cfg.GVisor.to(dataDir))})
	}
	if cfg.Firecracker != nil {
		backs = append(backs, back{name: "firecracker", b: sandboxrt.NewFirecrackerBackend(cfg.Firecracker.to(dataDir))})
	}
	if len(backs) == 0 {
		return nil
	}
	// Order by policy: the configured Default goes first; the rest keep order.
	def := strings.ToLower(strings.TrimSpace(cfg.Default))
	opts := []sandboxrt.Option{sandboxrt.WithLogger(log)}
	if def != "" {
		for _, bk := range backs {
			if bk.name == def {
				opts = append(opts, sandboxrt.WithBackend(bk.b))
			}
		}
	}
	for _, bk := range backs {
		if def != "" && bk.name == def {
			continue
		}
		opts = append(opts, sandboxrt.WithBackend(bk.b))
	}
	names := make([]string, 0, len(backs))
	for _, bk := range backs {
		names = append(names, bk.name)
	}
	log.Info("sandbox-runtime: isolated execution runtime wired (XVII/XVIII now ACT)", "backends", strings.Join(names, ","), "default", def)
	return sandboxrt.New(opts...)
}

// sandboxInstanceRoot is where a backend keeps its runs' instance directories when the
// operator names none: <data>/sandboxrt, 0700 as the backends make it. Each run's spec files
// there carry the job's key (its proxy URL); the root is protected as the data directory is
// (sandboxInstanceRoots). The system's temporary directory, the backends' own default, may be
// registered as a folder. Both backends share the root (an instance directory is named for
// its backend), which keeps the gVisor relay socket, <root>/<instance>/proxy.sock, within the
// 107-byte Unix socket limit for a data directory of up to 35 bytes (a run named by a UUID,
// its counter up to six digits), /var/lib/olivares among them; a longer path fails the run
// naming the limit (startProxyRelay). A relative data directory is the one the engine opens
// from its working directory, and is made absolute against it; only an engine with no data
// directory leaves the backend's own default.
func sandboxInstanceRoot(dataDir string) string {
	if dir := absRoot(strings.TrimSpace(dataDir)); filepath.IsAbs(dir) {
		return filepath.Join(filepath.Clean(dir), "sandboxrt")
	}
	return ""
}

// absRoot makes a configured directory absolute against the engine's working directory,
// which is where a relative one is opened, so the directory the confinement protects is the
// one the backend uses. Empty stays empty.
func absRoot(dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// sandboxInstanceRoots are the directories the configured backends keep their runs in, as
// the engine uses them: the gVisor bundle_root and state_root and the Firecracker
// chroot_base, an operator's own or sandboxInstanceRoot. A run's spec files, and runsc's
// state under its root, carry the job's key, so the sessions module protects these as it
// protects the data directory (sessions.ProtectServerFiles): no session child reaches them,
// and the folder rule refuses a folder at or above one, wherever the operator put it.
func (c sandboxRuntimeConfig) instanceRoots(dataDir string) []string {
	var roots []string
	if c.GVisor != nil {
		g := c.GVisor.to(dataDir)
		roots = append(roots, g.BundleRoot)
		if g.StateRoot != "" {
			roots = append(roots, g.StateRoot)
		}
	}
	if c.Firecracker != nil {
		roots = append(roots, c.Firecracker.to(dataDir).ChrootBase)
	}
	return roots
}

func (c gvisorCfgJSON) to(dataDir string) sandboxrt.GVisorConfig {
	c.BundleRoot, c.StateRoot = absRoot(c.BundleRoot), absRoot(c.StateRoot)
	if c.BundleRoot == "" {
		c.BundleRoot = sandboxInstanceRoot(dataDir)
	}
	return sandboxrt.GVisorConfig{
		Binary: c.Binary, StateRoot: c.StateRoot, BundleRoot: c.BundleRoot, RootfsDir: c.RootfsDir,
		HarnessPath: c.HarnessPath, Platform: c.Platform, Network: c.Network, ProxySocket: c.ProxySocket, Timeout: secs(c.TimeoutSecs),
	}
}

func (c fcCfgJSON) to(dataDir string) sandboxrt.FirecrackerConfig {
	if c.ChrootBase = absRoot(c.ChrootBase); c.ChrootBase == "" {
		c.ChrootBase = sandboxInstanceRoot(dataDir)
	}
	return sandboxrt.FirecrackerConfig{
		Binary: c.Binary, Jailer: c.Jailer, ChrootBase: c.ChrootBase, KernelImage: c.KernelImage,
		RootfsImage: c.RootfsImage, HarnessPath: c.HarnessPath, VcpuCount: c.VcpuCount,
		MemSizeMib: c.MemSizeMib, Timeout: secs(c.TimeoutSecs),
	}
}

// secs is a whole number of seconds from an operator file as a duration.
func secs(n int) time.Duration { return time.Duration(n) * time.Second }
