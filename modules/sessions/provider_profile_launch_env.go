// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

// A profile's launch environment (launch_env): extra environment variables each new session
// of the profile's tool gets, like a per-instance environment, governed the way
// launch_args are (provider_profile_launch_terms.go). The engine owns an allow-list of
// variable names per tool and how each value is checked; a name that touches credentials,
// where the tool's traffic goes, files and folders, permissions, the sandbox, MCP servers
// or the engine's own variables is refused with 422 by its family, and any name the list
// does not name is refused too. The list is checked when the environment is declared and
// again at each launch, and every change is one ledger event with the launch terms.
const (
	maxLaunchEnv          = 16
	maxLaunchEnvValueSize = 256
)

// Settings on an owned profile belong to its owner. The retirement step selects
// the profile by owner_ref and removes its entire map, regardless of the values.
var profileLaunchEnvContent = &model.ColumnDecl{
	Form: model.FormScan, Class: model.ClassEvidence,
	ContentErasure: &model.ContentErasure{
		Reader: retirementModule,
		Rule:   "Clear launch settings of the removed person's own profiles, including retired profiles: provider_account_owner_removal.go:195-218",
	},
}

// launchEnvSpec checks one allowed variable's value.
type launchEnvSpec struct {
	value func(string) bool
}

// wholeNumberIn accepts a plain decimal whole number from lo to hi.
func wholeNumberIn(lo, hi int) func(string) bool {
	return func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= lo && n <= hi && strconv.Itoa(n) == v
	}
}

// switchedOn accepts the one value that turns a tool's own switch on.
func switchedOn(v string) bool { return v == "1" }

// launchEnvAllowList is the engine's list per tool (a name on it may still contain a word a
// refused family uses, such as MAX_THINKING_TOKENS: the list, not the word, decides): Claude Code's documented variables that
// change only how a session runs (limits, timeouts, what it reports home). A tool that is
// absent, or whose launch the engine owns end to end through a protocol, allows none.
var launchEnvAllowList = map[string]map[string]launchEnvSpec{
	providerDriverClaude: {
		"MAX_THINKING_TOKENS":                      {value: wholeNumberIn(0, 128000)},
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":            {value: wholeNumberIn(1, 128000)},
		"BASH_DEFAULT_TIMEOUT_MS":                  {value: wholeNumberIn(1000, 3600000)},
		"BASH_MAX_TIMEOUT_MS":                      {value: wholeNumberIn(1000, 3600000)},
		"BASH_MAX_OUTPUT_LENGTH":                   {value: wholeNumberIn(1, 10000000)},
		"DISABLE_TELEMETRY":                        {value: switchedOn},
		"DISABLE_ERROR_REPORTING":                  {value: switchedOn},
		"DISABLE_COST_WARNINGS":                    {value: switchedOn},
		"DISABLE_NON_ESSENTIAL_MODEL_CALLS":        {value: switchedOn},
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": {value: switchedOn},
	},
}

// forbiddenLaunchEnv names the families a launch variable may never touch, so a refusal
// says why rather than only "not allowed".
func forbiddenLaunchEnv(name string) (string, bool) {
	n := strings.ToUpper(name)
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(n, p) })
	}
	switch {
	case strings.HasPrefix(n, "OLIVARES_"), n == envDisableAutoupdater, n == envAutoCompactWindow, n == cliruntime.ClaudeEnvEnableToolSearch:
		return "the engine sets it itself", true
	case has("KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "AUTH", "CREDENTIAL", "OAUTH"):
		return "it carries a credential", true
	case has("URL", "PROXY", "ENDPOINT", "HOST", "BEDROCK", "VERTEX", "REGION", "PROJECT"):
		return "it changes where the tool's traffic goes", true
	case has("PERMISSION", "BYPASS", "DANGEROUS", "APPROVAL", "ALLOWED", "SANDBOX"):
		return "it changes what the session is permitted to do", true
	case has("MCP"):
		return "it changes the MCP servers the session reaches", true
	case has("HOME", "PATH", "DIR", "CONFIG", "SETTING", "SHELL", "PRELOAD", "TMP"), n == "PWD", n == "CWD":
		return "it changes the files, folders or settings the tool uses", true
	}
	return "", false
}

func launchEnvRefusal(msg string) error {
	return &runErr{http.StatusUnprocessableEntity, msg}
}

// allowedEnvNames is the tool's allow-list, sorted, for a refusal to name.
func allowedEnvNames(driver string) []string {
	names := make([]string, 0, len(launchEnvAllowList[driver]))
	for n := range launchEnvAllowList[driver] {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// validateLaunchEnv checks a declaration (or a stored one, at launch) against the tool's
// allow-list: each name on the list, each value as the list checks it.
func validateLaunchEnv(driver string, env map[string]string) error {
	if len(env) == 0 {
		return nil
	}
	if len(env) > maxLaunchEnv {
		return launchEnvRefusal("launch_env holds at most " + strconv.Itoa(maxLaunchEnv) + " variables")
	}
	allowed := launchEnvAllowList[driver]
	for _, name := range sortedEnvNames(env) {
		value := env[name]
		spec, ok := allowed[name]
		if !ok {
			// Off the list: say the family when the name belongs to one, so the refusal
			// says why. A name on the list is the engine's own word and needs no family.
			if reason, forbidden := forbiddenLaunchEnv(name); forbidden {
				return launchEnvRefusal("environment variable " + strconv.Quote(name) + " is refused: " + reason)
			}
			if len(allowed) == 0 {
				return launchEnvRefusal("this tool takes no environment variables: the engine owns its whole launch")
			}
			return launchEnvRefusal("environment variable " + strconv.Quote(name) + " is not on this tool's allow-list (" + strings.Join(allowedEnvNames(driver), ", ") + ")")
		}
		if value == "" || len(value) > maxLaunchEnvValueSize || strings.ContainsAny(value, "\x00\r\n") || !spec.value(value) {
			return launchEnvRefusal("environment variable " + name + " does not take the value " + strconv.Quote(value))
		}
	}
	return nil
}

// launchEnvVars is the declaration as the child's variables, in name order.
func launchEnvVars(env map[string]string) []EnvVar {
	out := make([]EnvVar, 0, len(env))
	for _, name := range sortedEnvNames(env) {
		out = append(out, EnvVar{Name: name, Value: env[name]})
	}
	return out
}

func sortedEnvNames(env map[string]string) []string {
	names := make([]string, 0, len(env))
	for n := range env {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// encodeLaunchEnv stores a declaration; none stores NULL.
func encodeLaunchEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	raw, _ := json.Marshal(env)
	return string(raw)
}

// decodeLaunchEnv reads the stored column; an unreadable value reads as a declaration the
// launch must refuse (validateLaunchEnv rejects the marker), never as none.
func decodeLaunchEnv(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	var env map[string]string
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return map[string]string{"UNREADABLE_LAUNCH_ENV": "1"}
	}
	return env
}
