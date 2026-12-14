// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

// Qwen Code 0.28.4 searches with the ripgrep its npm package bundles (vendor/ripgrep/<platform>/rg)
// unless its setting tools.useBuiltinRipgrep is false; then it runs the rg on its PATH, or its own
// search when there is none. Under the Olivares SELinux policy a tool runs no installed program in
// its own domain (N-TOOL-PROGRAM-RUN), so the bundled rg is refused at every search, and the audit
// log records each refusal. Where SELinux enforces and the engine runs in olivares_t, a Qwen Code
// session therefore gets that setting in a system defaults file of its run, named by
// QWEN_CODE_SYSTEM_DEFAULTS_PATH: the lowest of Qwen Code's settings layers, so the person's and the
// folder's own settings still decide. prepareToolSearch puts the engine's pinned ripgrep first on
// its PATH. A person who runs Qwen Code in a terminal runs the bundled rg, which the terminal may run
// in place (TERM-45).
const (
	providerDriverQwenCode = "qwen-code"
	envQwenSystemDefaults  = "QWEN_CODE_SYSTEM_DEFAULTS_PATH"
	qwenSystemDefaults     = `{"tools":{"useBuiltinRipgrep":false}}` + "\n"
)

// qwenHostSystemDefaults is the system defaults file Qwen Code reads when no variable names one. A
// host that has one keeps it: the session's file would replace it, not add to it. A variable so a
// test can stand for such a host.
var qwenHostSystemDefaults = "/etc/qwen-code/system-defaults.json"

// prepareQwenSearch writes the run's Qwen Code system defaults and names them on the launch (see
// above). A container, a run on another node, a launch that names its own defaults file and a host
// with its own are left as they are.
func (m *Module) prepareQwenSearch(runCtx context.Context, p CreateRunParams, spec *LaunchSpec, runRef string) error {
	if launchDriverKey(p) != providerDriverQwenCode || spec.Isolation == IsolationContainer || spec.RunOn != "" ||
		m.rt.hookDataDir == "" || envNamed(spec.Env, envQwenSystemDefaults) || !selinuxEnforcing() || !selinuxEngineConfined() {
		return nil
	}
	if _, err := os.Lstat(qwenHostSystemDefaults); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	path, err := writeRunFile(filepath.Join(m.rt.hookDataDir, "run", runRef), "qwen-system-defaults-*", qwenSystemDefaults)
	if err != nil {
		m.warnf("sessions: Qwen Code's search settings could not be written", "run_ref", runRef, "err", redactErr(err))
		return &runErr{http.StatusServiceUnavailable, "Qwen Code's search settings could not be written on this node; the launch is denied"}
	}
	context.AfterFunc(runCtx, func() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.warnf("sessions: a session's Qwen Code search settings could not be removed; delete it by hand",
				"run_ref", runRef, "path", path, "err", redactErr(err))
		}
	})
	setLaunchEnv(spec, envQwenSystemDefaults, path)
	spec.AllowRead(path)
	return nil
}
