// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"bytes"
	"context"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// probeSpec is one bounded execution of a tool.
type probeSpec struct {
	Exe  string
	Args []string
	// Env is the complete environment; nothing is inherited.
	Env []string
	Dir string
	// Write are the paths a confined probe may write (its scratch home).
	Write []string
	// Read are the paths a confined probe may read beyond its program's own
	// (confine.ProgramReadDirs): an npm agent's probe runs node, and reads the
	// package.json of the agent's lib/<program> tree.
	Read []string
	// Budget is the time the tool has to exit on its own; after it the process
	// group receives SIGTERM, and Grace later SIGKILL.
	Budget time.Duration
	Grace  time.Duration
}

const probeOutputCap = 64 << 10

// cappedBuffer keeps the first probeOutputCap bytes and discards the rest, so a
// tool that floods stdout cannot grow the receipt or the process.
type cappedBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	room := probeOutputCap - c.buf.Len()
	if room <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > room {
		c.truncated = true
		c.buf.Write(p[:room])
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) String() string {
	s := c.buf.String()
	if c.truncated {
		s += "…[truncated]"
	}
	return s
}

func envNames(env []string) []string {
	names := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// probeRefusalBytes bounds the tool output a refusal carries. Node prints the
// error, its stack and its code on separate lines, so the first line alone
// ("node:internal/modules/run_main:76") names no cause; an output over the bound
// keeps its head and its tail, where the code and the runtime version are.
const (
	probeRefusalBytes = 2048
	probeRefusalHead  = 1280
)

// probeOutputExcerpt returns s trimmed, and for a longer output its head and tail.
func probeOutputExcerpt(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= probeRefusalBytes {
		return s
	}
	head := strings.ToValidUTF8(s[:probeRefusalHead], "")
	tail := strings.ToValidUTF8(s[len(s)-(probeRefusalBytes-probeRefusalHead):], "")
	return head + "\n…\n" + tail
}

// firstLine returns the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// firstVersionToken returns the version a vendor --version line reports. The
// vendors do not agree on where it goes: Claude Code prints "2.1.275 (Claude
// Code)", Grok Build and Codex print the name first ("grok 1.0.34
// (5e9a58528b76)", "codex-cli 0.154.0"), and OpenCode 2.4+ prefixes a v
// ("opencode v2.4.4"). Reading the first field as the version therefore
// refuses real releases, so the first version-shaped field (with any leading
// v stripped) is what counts. An empty line has no token.
func firstVersionToken(line string) string {
	fields := strings.Fields(line)
	for _, f := range fields {
		v := strings.TrimPrefix(f, "v")
		if ValidVersion(v) {
			return v
		}
	}
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// ChildCommand builds a child with the paths it may write (rw) and read (ro);
// the composition confines it there like a session child, which also clears a
// root engine's capabilities. The program itself is readable, and so is the
// lib/<program> beside its bin/ (the shared policy grants it).
type ChildCommand func(ctx context.Context, rw, ro []string, program string, args ...string) (*exec.Cmd, error)

// TrackedChildCommand is ChildCommand returning an idempotent release function
// that must be called on start error or once the child has exited, releasing
// its entry in the process's persons-roots registry.
type TrackedChildCommand func(ctx context.Context, rw, ro []string, program string, args ...string) (*exec.Cmd, func(), error)

type childCommandKey struct{}

// withChildCommand hands the engine's ChildCommand to the probes of one call;
// the providers start them and the Provider interface does not carry it.
func withChildCommand(ctx context.Context, build ChildCommand) context.Context {
	if build == nil {
		return ctx
	}
	return withTrackedChildCommand(ctx, func(ctx context.Context, rw, ro []string, program string, args ...string) (*exec.Cmd, func(), error) {
		cmd, err := build(ctx, rw, ro, program, args...)
		return cmd, func() {}, err
	})
}

func withTrackedChildCommand(ctx context.Context, build TrackedChildCommand) context.Context {
	if build == nil {
		return ctx
	}
	return context.WithValue(ctx, childCommandKey{}, build)
}

// newProbeCmd builds the probe with the engine's TrackedChildCommand, or
// unconfined, as the engine user, when none is wired. A builder error stops the
// probe; it never falls back to an unconfined start.
func newProbeCmd(ctx context.Context, spec probeSpec, out *cappedBuffer) (*exec.Cmd, func(), error) {
	build, _ := ctx.Value(childCommandKey{}).(TrackedChildCommand)
	if build == nil {
		build = func(ctx context.Context, _, _ []string, program string, args ...string) (*exec.Cmd, func(), error) {
			return exec.CommandContext(ctx, program, args...), func() {}, nil // #nosec G204 -- spec.Exe is the absolute path of the staged file whose size and SHA-256 were just verified, or a detected path the operator named explicitly with --probe; args are fixed literals per provider
		}
	}
	cmd, release, err := build(ctx, spec.Write, spec.Read, spec.Exe, spec.Args...)
	if err != nil {
		return nil, nil, err
	}
	if release == nil {
		release = func() {}
	}
	cmd.Env = spec.Env
	cmd.Dir = spec.Dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Stdin = nil
	return cmd, release, nil
}

// probeVersion identifies the client version in the vendor's bounded output.
// Ollama can print a daemon version first, followed by a differing client.
func probeVersion(driver, output string) string {
	if registryDriver(driver) {
		return registryProbeVersion(output)
	}
	if driver == DriverOllama {
		for _, line := range strings.Split(output, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "Warning: client version is ") {
				return firstVersionToken(strings.TrimPrefix(strings.TrimSpace(line), "Warning: client version is "))
			}
		}
	}
	return firstVersionToken(output)
}
