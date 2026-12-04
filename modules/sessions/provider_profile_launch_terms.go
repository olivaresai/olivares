// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ProbedProgram is what the engine's version probe ran for a profile's binary path: the
// exact file (symlinks resolved), its identity when the probe finished, and the version
// line it printed. The launch runs that file and only while it is still that file
// (probedIsLaunched).
type ProbedProgram struct {
	Path    string
	Info    fs.FileInfo
	Version string
}

// A profile's launch terms beside its session policy: the executable a launch runs
// (binary_path) and the extra arguments it passes (launch_args). Both decide what a
// launch may do, so both are governed by the engine, never by the caller's word:
//
//   - binary_path is one of the executables the engine itself detected for the
//     profile's tool (WithToolBinaries), set by a superadmin only, and version-probed
//     before each launch. A path the engine no longer detects, or whose probe fails,
//     refuses the launch; nothing else runs in its place.
//   - launch_args pass an allow-list the engine owns per tool. Flags that touch
//     permissions, sandbox, settings, MCP configuration or extra directories are
//     refused with 422 by name; any flag the list does not name is refused too. The
//     list is checked when the arguments are declared and again at each launch.
//
// Every change of either is one ledger event (sessions.provider_profile.launch_terms).

// maxLaunchArgs and maxLaunchArgBytes bound a declaration.
const (
	maxLaunchArgs     = 16
	maxLaunchArgBytes = 256
)

// launchArgSpec is one allowed flag and how its value is checked; a nil value takes none.
type launchArgSpec struct {
	value func(string) bool
}

var launchModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,127}$`)

// launchArgAllowList is the engine's list per tool. A tool that is absent, or whose
// launch the engine owns end to end through a protocol (Codex app-server, ACP), allows
// no argument: an extra flag there would change the protocol the engine speaks.
var launchArgAllowList = map[string]map[string]launchArgSpec{
	providerDriverClaude: {
		// How many agentic turns a --print session may take before it stops.
		"--max-turns": {value: func(v string) bool {
			n, err := strconv.Atoi(v)
			return err == nil && n >= 1 && n <= 1000 && strconv.Itoa(n) == v
		}},
		// The model Claude Code falls back to when the chosen one is overloaded.
		"--fallback-model": {value: launchModelID.MatchString},
	},
}

// forbiddenLaunchArg names the families a launch argument may never touch, so a refusal
// says why rather than only "not allowed".
func forbiddenLaunchArg(flag string) (string, bool) {
	f := strings.ToLower(strings.TrimLeft(flag, "-"))
	switch {
	case strings.Contains(f, "permission"), strings.Contains(f, "dangerously"), strings.Contains(f, "allowedtools"),
		strings.Contains(f, "allowed-tools"), strings.Contains(f, "disallowed"), strings.Contains(f, "bypass"),
		strings.Contains(f, "approval"), strings.Contains(f, "yolo"), f == "tools":
		return "it changes what the session is permitted to do", true
	case strings.Contains(f, "sandbox"):
		return "it changes the session's sandbox", true
	case strings.Contains(f, "setting"), strings.Contains(f, "config"), f == "c", f == "profile":
		return "it changes the tool's settings or configuration", true
	case strings.Contains(f, "mcp"):
		return "it changes the MCP servers the session reaches", true
	case strings.Contains(f, "dir"), f == "cd":
		return "it gives the session another directory", true
	}
	return "", false
}

func launchArgsRefusal(msg string) error {
	return &runErr{http.StatusUnprocessableEntity, msg}
}

// validateLaunchArgs checks a declaration (or a stored one, at launch) against the tool's
// allow-list: each allowed flag once, in the "--flag value" form, and nothing else.
func validateLaunchArgs(driver string, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if len(args) > maxLaunchArgs {
		return launchArgsRefusal("launch_args holds at most " + strconv.Itoa(maxLaunchArgs) + " entries")
	}
	for _, a := range args {
		if a == "" || len(a) > maxLaunchArgBytes || strings.ContainsAny(a, "\x00\r\n") {
			return launchArgsRefusal("each launch argument is one line of at most " + strconv.Itoa(maxLaunchArgBytes) + " bytes")
		}
	}
	allowed := launchArgAllowList[driver]
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if reason, ok := forbiddenLaunchArg(strings.SplitN(flag, "=", 2)[0]); ok && strings.HasPrefix(flag, "-") {
			return launchArgsRefusal("launch argument " + strconv.Quote(flag) + " is refused: " + reason)
		}
		spec, ok := allowed[flag]
		if !ok {
			if len(allowed) == 0 {
				return launchArgsRefusal("this tool takes no launch arguments: the engine owns its whole launch")
			}
			return launchArgsRefusal("launch argument " + strconv.Quote(flag) + " is not on this tool's allow-list (" + strings.Join(allowedFlags(driver), ", ") + ")")
		}
		if seen[flag] {
			return launchArgsRefusal("launch argument " + strconv.Quote(flag) + " is given twice")
		}
		seen[flag] = true
		if spec.value != nil {
			if i+1 >= len(args) || !spec.value(args[i+1]) {
				return launchArgsRefusal("launch argument " + strconv.Quote(flag) + " needs a valid value after it")
			}
			i++
		}
	}
	return nil
}

func allowedFlags(driver string) []string {
	out := make([]string, 0, len(launchArgAllowList[driver]))
	for flag := range launchArgAllowList[driver] {
		out = append(out, flag)
	}
	slices.Sort(out)
	return out
}

func encodeLaunchArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	raw, _ := json.Marshal(args)
	return string(raw)
}

// decodeLaunchArgs reads the stored column; an unreadable value reads as a declaration the
// launch must refuse (validateLaunchArgs rejects the marker), never as none.
func decodeLaunchArgs(raw string) []string {
	if raw == "" {
		return nil
	}
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return []string{"--unreadable-launch-args"}
	}
	return args
}

// validateBinaryPath checks a superadmin's choice: the administrative step-up (choosing
// what every later launch runs is running a host executable, which Detect's probe also
// gates), the deployment pin, then the engine's own detection. Withdrawing needs none of
// them.
func (m *Module) validateBinaryPath(ctx context.Context, actor auth.Principal, driver, path string) error {
	if !actor.Superadmin || actor.Kind != auth.KindUser {
		return &runErr{http.StatusForbidden, "only a superadmin chooses the executable a profile runs"}
	}
	if path == "" {
		return nil
	}
	if !auth.StepUpSatisfied(ctx, actor) {
		refusal := auth.StepUpRefusal(ctx, actor)
		if errors.Is(refusal, auth.ErrRightsDataStale) {
			return &codedRunErr{&runErr{http.StatusForbidden, refusal.Error()}, "rights_data_stale"}
		}
		if errors.Is(refusal, auth.ErrStepUpPolicyUnavailable) {
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, auth.StepUpPolicyUnavailableSentence}, "policy_unavailable"}
		}
		return &codedRunErr{&runErr{http.StatusForbidden, refusal.Error()}, "step_up_required"}
	}
	if err := m.pinnedToolRefusal(driver); err != nil {
		return err
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") {
		return &runErr{http.StatusUnprocessableEntity, "binary_path must be an exact absolute path the engine detected for this tool"}
	}
	return m.detectedBinary(ctx, driver, path)
}

// pinnedToolRefusal refuses a profile's binary path on a node whose deployment pins the
// tool's executable (OLIVARES_SESSION_RUNTIME_*_BIN): the host's explicit choice wins, and
// it is said rather than silently applied.
func (m *Module) pinnedToolRefusal(driver string) error {
	if m.explicitToolProgram(driver) == "" {
		return nil
	}
	name := "the deployment's pin for this tool"
	if facts, ok := driverfacts.Lookup(driver); ok && facts.RuntimeBinEnv != "" {
		name = facts.RuntimeBinEnv
	}
	return conflictErr("this node pins the tool's executable with " + name + ", which wins over a profile's binary path; unset it, or clear the profile's binary path")
}

func (m *Module) detectedBinary(ctx context.Context, driver, path string) error {
	if m.rt.detectedPrograms == nil {
		return &runErr{http.StatusServiceUnavailable, "this engine cannot detect the tool's executables, so no binary path can be chosen or used"}
	}
	found, err := m.rt.detectedPrograms(ctx, driver)
	if err != nil {
		m.warnf("sessions: tool executables could not be detected", "driver", driver, "error", redactErr(err))
		return &runErr{http.StatusServiceUnavailable, "the tool's executables could not be detected; try again"}
	}
	if !slices.Contains(found, path) {
		return &runErr{http.StatusUnprocessableEntity, "binary_path " + strconv.Quote(path) + " is not an executable the engine detected for " + driver}
	}
	return nil
}

// profileBinaryProgram is the launch's check of a profile's chosen executable: no
// deployment pin, still detected, and its version probe succeeds. It runs before each
// launch and resume, and answers the exact file the probe ran.
func (m *Module) profileBinaryProgram(ctx context.Context, driver, path string) (ProbedProgram, error) {
	if err := m.pinnedToolRefusal(driver); err != nil {
		return ProbedProgram{}, err
	}
	if err := m.detectedBinary(ctx, driver, path); err != nil {
		var re *runErr
		if errors.As(err, &re) && re.status == http.StatusUnprocessableEntity {
			return ProbedProgram{}, &runErr{http.StatusServiceUnavailable, "the profile's executable " + path + " is no longer detected on this node; a superadmin chooses another in the profile's runtime"}
		}
		return ProbedProgram{}, err
	}
	if m.rt.probeProgram == nil {
		return ProbedProgram{}, &runErr{http.StatusServiceUnavailable, "this engine cannot probe the profile's executable, so it does not run it"}
	}
	probed, err := m.rt.probeProgram(ctx, driver, path)
	if err != nil || strings.TrimSpace(probed.Version) == "" || probed.Path == "" {
		m.warnf("sessions: the profile's executable failed its version probe", "driver", driver, "path", path, "error", redactErr(err))
		return ProbedProgram{}, &runErr{http.StatusServiceUnavailable, "the profile's executable " + path + " did not report its version; the session was not started"}
	}
	m.debugf("sessions: the profile's executable answered its version probe", "driver", driver, "path", probed.Path, "version", probed.Version)
	return probed, nil
}

// probedIsLaunched holds the launch to the file the probe ran: the program the launch froze
// at path (toolProgramIdentity) must be the same file, with the same size and modification
// time. The file is compared, not the spelling of its path, which the two sides
// canonicalize differently. Anything else was never probed, and the launch is refused. A
// launch with no profile binary (probed nil) checks nothing here.
func probedIsLaunched(probed *ProbedProgram, path string, identity fs.FileInfo) error {
	if probed == nil {
		return nil
	}
	if probed.Info != nil && identity != nil && os.SameFile(probed.Info, identity) &&
		probed.Info.Size() == identity.Size() && probed.Info.ModTime().Equal(identity.ModTime()) {
		return nil
	}
	return &runErr{http.StatusServiceUnavailable, "the profile's executable " + path + " changed after its version probe; the session was not started"}
}

// appendProfileLaunchTermsAudit records the profile's launch terms after a change, in the
// transaction that stored them.
func appendProfileLaunchTermsAudit(ctx context.Context, sc store.Scope, actor auth.Principal, profile ProviderProfile) error {
	args := profile.LaunchArgs
	if args == nil {
		args = []string{}
	}
	env := profile.LaunchEnv
	if env == nil {
		env = map[string]string{}
	}
	event, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
		Action: "sessions.provider_profile.launch_terms", TargetKind: providerProfileKind, TargetID: profile.ID,
		Meta: map[string]any{"profile_ref": profile.Ref, "binary_path": profile.BinaryPath, "launch_args": args, "launch_env": env},
	})
	if err == nil && event.Seq == 0 {
		return errors.New("provider profile launch terms audit was not persisted")
	}
	return err
}
