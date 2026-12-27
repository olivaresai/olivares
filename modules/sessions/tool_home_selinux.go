// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/hostcmd"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// toolSELinuxDomain is the domain a session's tool runs in under the product's SELinux policy
// (packaging/selinux: the tool's program is olivares_tool_exec_t and its exec enters this one).
const toolSELinuxDomain = "olivares_tool_t"

// toolHomeAccess asks the kernel's SELinux policy whether domain may use the directory dir as
// the tool's home (search, read and change its entries), or only pass through it when through
// is set (search). It answers errSELinuxCannotLook when the policy cannot be asked. A variable
// so tests can stand for a policy.
var toolHomeAccess = selinuxDirAccess

// errSELinuxCannotLook is the answer of toolHomeAccess when the kernel cannot be asked, and
// errSELinuxLabelUnread (which is one) when a directory's label could not be read.
var (
	errSELinuxCannotLook  = errors.New("the SELinux policy cannot be asked")
	errSELinuxLabelUnread = fmt.Errorf("%w: a directory's label could not be read", errSELinuxCannotLook)
)

// toolHomeLaunchRefusal refuses, before anything starts, a native launch whose tool could not
// reach its own configuration home: SELinux enforcing, the engine in its domain, and the policy
// answering that the tool's domain may not use the home or pass a directory on its way there. A
// tool that cannot reach its configuration home does not say so when it starts: Claude Code
// 2.1.330 and later refuses every file write and every redirect it is asked for, an older one
// runs without its transcript. The directories the session's mount namespace covers (an
// isolated root, see personHomesIsolation) are not on the tool's way: it passes the covering
// filesystem instead.
//
// The check is a diagnostic: SELinux itself still refuses what its policy refuses. So a check
// that cannot look never refuses: when the policy cannot be asked (the engine may not ask, as
// under a policy package older than the server; the kernel's interface is absent), when SELinux
// is permissive or disabled, or when the engine runs outside its domain, the launch goes on and
// the server log says once why the check did not look and what makes it look (noteToolHomeCheck);
// `olivares doctor` reads the same from ToolHomeCheckFile. It refuses only on the policy's answer.
func toolHomeLaunchRefusal(spec LaunchSpec, home *ProviderHomeSnapshot) error {
	if home == nil {
		return nil
	}
	dir := strings.TrimSpace(home.ConfigHome)
	if dir == "" {
		dir = strings.TrimSpace(home.UserHome)
	}
	name := toolDisplayName(home.Driver)
	return homeLaunchRefusal(spec, toolSELinuxDomain, dir, func(blocked string, err error) string {
		return toolHomeRefusal(name, dir, blocked, err)
	})
}

// terminalHomeLaunchRefusal is toolHomeLaunchRefusal for a person's terminal: its shell, in the
// terminal's own domain, must reach the HOME it is given (terminalSpec).
func terminalHomeLaunchRefusal(spec LaunchSpec, home string) error {
	domain := spec.ConfinementExecDomain
	if domain == "" {
		return nil
	}
	return homeLaunchRefusal(spec, domain, home, func(blocked string, err error) string {
		return homeRefusal("the terminal was not started: its shell", "its home", home, blocked, err)
	})
}

// homeLaunchRefusal asks the loaded policy whether domain may pass through every directory on
// the way to dir that the launch's mount namespace does not cover, and use dir itself; refused
// words the refusal.
func homeLaunchRefusal(spec LaunchSpec, domain, dir string, refused func(blocked string, err error) string) error {
	if spec.Isolation == IsolationContainer || spec.RunOn != "" || spec.Confinement == nil {
		return nil
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return nil
	}
	if !selinuxEnforcing() || !selinuxEngineConfined() {
		noteToolHomeCheck(toolHomeLookout())
		return nil
	}
	dir = resolvedPath(dir)
	isolations := spec.ConfinementMounts.Isolate
	if len(personsRootsOf(spec)) > 0 {
		var roots []personsRootEntry
		for _, r := range personsRootsOf(spec) {
			roots = append(roots, r.snapshot()...)
		}
		if covers, _, err := personsCover(spec, *spec.Confinement, roots); err == nil && len(covers) > 0 {
			isolations = append(append([]coreconfine.DirIsolate{}, isolations...), covers...)
		}
	}
	covered := func(path string) bool {
		for _, iso := range isolations {
			if iso.Keep != "" && pathWithin(path, iso.Root) && !pathWithin(path, iso.Keep) {
				return true
			}
		}
		return false
	}
	for path, through := dir, false; ; path, through = filepath.Dir(path), true {
		if !covered(path) {
			if err := toolHomeAccess(domain, path, through); errors.Is(err, errSELinuxCannotLook) {
				noteToolHomeCheck(cannotAskLookout(err))
				return nil
			} else if err != nil {
				noteToolHomeCheck(ToolHomeCheckAsks, "", "")
				return &runErr{http.StatusServiceUnavailable, refused(path, err)}
			}
		}
		if parent := filepath.Dir(path); parent == path {
			noteToolHomeCheck(ToolHomeCheckAsks, "", "")
			return nil
		}
	}
}

// toolHomeRefusal says which directory keeps the tool out of its home, and what fixes it. Every
// path it names is the launcher's own home or a directory above it.
func toolHomeRefusal(name, home, blocked string, cause error) string {
	return homeRefusal("the session was not started: "+name, "its configuration home", home, blocked, cause) +
		" Without that home it would refuse every file it is asked to write."
}

func homeRefusal(who, what, home, blocked string, cause error) string {
	return fmt.Sprintf("%s could not reach %s %s, because SELinux keeps it out of %s (%v). "+
		"An administrator brings the labels back with restorecon -RF %s as root on this server, "+
		"and updates the package olivares-selinux if that does not help.",
		who, what, home, blocked, cause, hostcmd.Word(blocked))
}

// The states of the start check on this server (ToolHomeCheck.State).
const (
	// ToolHomeCheckAsks: SELinux enforces, the engine runs in its domain, and the loaded policy
	// answers the check before each native launch and terminal.
	ToolHomeCheckAsks = "asks"
	// ToolHomeCheckCannotLook: the check cannot ask the policy, so launches go on unchecked; the
	// reason says why and the remedy what makes it look.
	ToolHomeCheckCannotLook = "cannot_look"
	// ToolHomeCheckNotApplicable: the host has no SELinux and no Olivares AI policy package:
	// nothing for the check to ask, and nothing SELinux could keep a tool from.
	ToolHomeCheckNotApplicable = "not_applicable"
)

// ToolHomeCheckFile is the record's name in the engine's data directory, which `olivares doctor`
// reads.
const ToolHomeCheckFile = "tool-home-check.json"

// ToolHomeCheck is what the engine last found about its start check: whether it can ask the
// loaded SELinux policy whether a tool reaches its home.
type ToolHomeCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Remedy    string    `json:"remedy,omitempty"`
	// Server is the host whose engine checked: servers that share a data directory share the record.
	Server string `json:"server,omitempty"`
}

// ReadToolHomeCheck decodes the record an engine left in its data directory.
func ReadToolHomeCheck(raw []byte) (ToolHomeCheck, error) {
	var c ToolHomeCheck
	err := json.Unmarshal(raw, &c)
	return c, err
}

var (
	toolHomeCheckMu   sync.Mutex
	toolHomeCheckDir  string
	lastToolHomeCheck *ToolHomeCheck
	// toolHomeCheckLogged holds every reason the server log has given since the engine started,
	// so each is said once.
	toolHomeCheckLogged = map[string]bool{}
)

// CheckToolHomeLookout asks, once when the engine starts, whether the start check can ask the
// loaded policy, records the answer in dataDir (when named) for `olivares doctor`, logs a check
// that cannot look, and returns it. The composition root calls it.
func CheckToolHomeLookout(dataDir string) ToolHomeCheck {
	toolHomeCheckMu.Lock()
	if dataDir != "" {
		toolHomeCheckDir = dataDir
	}
	toolHomeCheckMu.Unlock()
	return noteToolHomeCheck(toolHomeLookout())
}

// toolHomeLookout says whether the start check can ask the loaded policy on this host, and, when
// it cannot, why and what makes it look.
func toolHomeLookout() (state, reason, remedy string) {
	enforce, err := os.ReadFile(selinuxEnforceFile)
	switch {
	case err != nil && !selinuxPolicyPackageInstalled():
		return ToolHomeCheckNotApplicable, "SELinux is not enabled on this host and the policy package olivares-selinux is not installed", ""
	case err != nil:
		return ToolHomeCheckCannotLook, "SELinux is disabled on this host (" + selinuxEnforceFile + " cannot be read), though the policy package olivares-selinux is installed: SELinux confines no session here",
			"to have SELinux confine sessions, set SELINUX=enforcing in /etc/selinux/config and restart the host"
	case strings.TrimSpace(string(enforce)) != "1":
		return ToolHomeCheckCannotLook, "SELinux is permissive on this host: it refuses nothing, so no launch is checked",
			"sudo setenforce 1, and SELINUX=enforcing in /etc/selinux/config to keep it at the next start of the host"
	case !selinuxEngineConfined() && deploymentOfEngine() == DeploymentContainer:
		return ToolHomeCheckCannotLook, "the engine runs in a container, outside the policy's domain " + coreconfine.EngineDomain + ": the container's own confinement applies",
			"nothing to repair for a container; on a host install the packages olivares and olivares-selinux"
	case !selinuxEngineConfined() && selinuxPolicyPackageInstalled():
		return ToolHomeCheckCannotLook, "the engine runs outside its SELinux domain " + coreconfine.EngineDomain,
			"sudo olivares doctor: its selinux-confinement check names why the engine left its domain"
	case !selinuxEngineConfined():
		return ToolHomeCheckCannotLook, "SELinux enforces on this host and the policy package olivares-selinux is not installed, so the engine runs outside its domain " + coreconfine.EngineDomain,
			"sudo dnf install olivares-selinux, then sudo systemctl restart olivares"
	}
	if err := toolHomeAccess(toolSELinuxDomain, "/", true); errors.Is(err, errSELinuxCannotLook) {
		return cannotAskLookout(err)
	}
	return ToolHomeCheckAsks, "", ""
}

// cannotAskLookout is the state, reason and remedy of a policy the check asked and could not
// ask: the cause names what failed.
func cannotAskLookout(cause error) (state, reason, remedy string) {
	remedy = "sudo dnf upgrade olivares-selinux: the policy package of the version of olivares installed here lets the engine ask"
	if errors.Is(cause, errSELinuxLabelUnread) {
		remedy = "sudo restorecon -RF on the directory the reason names, as root on this server"
	}
	return ToolHomeCheckCannotLook, "the server could not ask SELinux whether a tool may reach its home (" + cause.Error() + ")", remedy
}

// selinuxPolicyPackageInstalled reports whether the Olivares AI SELinux policy package is
// installed on this host.
func selinuxPolicyPackageInstalled() bool {
	for _, path := range selinuxPolicyPackages {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

// noteToolHomeCheck records what a start or a launch found: in memory, and in the data
// directory for doctor when it changed. A check that cannot look is logged once per reason
// since the engine started, at warning level, with its remedy. It returns the record.
func noteToolHomeCheck(state, reason, remedy string) ToolHomeCheck {
	c := ToolHomeCheck{CheckedAt: time.Now().UTC(), State: state, Reason: reason, Remedy: remedy, Server: engineNode()}
	toolHomeCheckMu.Lock()
	defer toolHomeCheckMu.Unlock()
	if state == ToolHomeCheckCannotLook && !toolHomeCheckLogged[reason] {
		toolHomeCheckLogged[reason] = true
		slog.Warn("sessions: the start check did not look whether a tool or shell can reach its home under SELinux; launches go on unchecked",
			"reason", reason, "remedy", remedy)
	}
	changed := lastToolHomeCheck == nil || lastToolHomeCheck.State != state || lastToolHomeCheck.Reason != reason
	lastToolHomeCheck = &c
	if changed && toolHomeCheckDir != "" {
		// A record that cannot be written is not a reason to refuse or to start anything.
		if raw, err := json.MarshalIndent(c, "", "  "); err == nil {
			tmp := filepath.Join(toolHomeCheckDir, ToolHomeCheckFile+".tmp")
			if os.WriteFile(tmp, append(raw, '\n'), 0o640) == nil {
				_ = os.Rename(tmp, filepath.Join(toolHomeCheckDir, ToolHomeCheckFile))
			}
		}
	}
	return c
}
