// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// stdioWaitDelay bounds how long Close's Wait may block after the process is
// signaled, so an unclosed pipe (e.g. held by an orphaned grandchild) cannot
// wedge shutdown forever.
const stdioWaitDelay = 5 * time.Second

// maxStdioFrame matches the HTTP response bound (MaxHTTPBody). It excludes CRLF.
// Scanner stops at this ceiling plus framing bytes; excess is terminal.
const maxStdioFrame = MaxHTTPBody

// stdioTransport speaks MCP over a subprocess's stdin/stdout as newline-delimited
// JSON-RPC (the MCP stdio transport). The subprocess is bound to the context it
// was created with, so a server-level timeout terminates it and unblocks reads.
type stdioTransport struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	out     *bufio.Reader
	scanner *bufio.Scanner
	readErr error

	// obs records governance-relevant server-initiated messages the read loop
	// skips while waiting for a response (deprecation posture, observer.go).
	obs requestObserver

	mu     sync.Mutex
	nextID int64
}

// newStdioTransport launches the configured MCP server as a subprocess and
// returns a transport over its stdio. The process gets serverEnv; the spec env is
// used only to connect and is never persisted.
func newStdioTransport(ctx context.Context, spec serverSpec) (*stdioTransport, error) {
	if spec.Command == "" {
		return nil, fmt.Errorf("mcp: stdio server %q has no command", spec.Name)
	}
	cmd := exec.CommandContext(ctx, spec.Command, spec.Args...) // #nosec G204 -- spec.Command/Args come from operator-owned MCP server config
	env, withheld, unset := serverEnv(os.Environ(), spec)
	cmd.Env = env
	cmd.Stderr = io.Discard // MCP stdio servers log to stderr; not our signal
	cmd.WaitDelay = stdioWaitDelay
	// Run the server in its own process group and make context cancellation kill
	// the whole group, so a server-level timeout reliably terminates the server
	// and any grandchildren (which would otherwise hold the pipe open). On
	// non-Unix this is a no-op and the default per-process kill applies.
	configureProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp: start %q: %w", spec.Command, err)
	}
	if spec.envSaid != nil {
		spec.envSaid.Do(func() {
			if len(withheld) > 0 {
				slog.Warn("mcp: this server starts without the variables that belong to the engine; if it needs one, name it in the server's env block: \"NAME\": \"env:NAME\"",
					"server", spec.Name, "withheld", withheld)
			}
			if len(unset) > 0 {
				slog.Warn("mcp: this server's env block names variables that are not set where the engine runs; it receives the text as it is written",
					"server", spec.Name, "unset", unset)
			}
		})
	}
	return &stdioTransport{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout)}, nil
}

// engineEnvPrefix is the family of the engine's own settings, secrets among them.
const engineEnvPrefix = "OLIVARES_"

// envReferencePrefix makes an env block value the name of a host variable: "env:NAME".
const envReferencePrefix = "env:"

// serverEnv is the environment of a server this source starts: the host's, without
// what belongs to the engine, then the spec's env block. Two kinds of host variable
// belong to the engine: every OLIVARES_* name, and every name the composition root
// withholds (Source.WithholdEnv). All the rest arrives as it is: PATH, HOME, the proxy
// settings and the server's own variables. A server that needs a withheld variable is
// given it by name in its env block, which is the operator's word and always arrives:
// a value as it is written, or "env:NAME" for the host's value of NAME, so a secret
// is not copied into the configuration. When the host does not have NAME, the value is
// text that only looks like a reference, and arrives as it is written. withheld lists
// the names that did not arrive, unset the names the host does not have, never a value.
func serverEnv(host []string, spec serverSpec) (env, withheld, unset []string) {
	given := make(map[string]string, len(spec.Env))
	named := make(map[string]bool, len(spec.Env))
	for name, value := range spec.Env {
		named[name] = true
		if from, ok := envReference(value); ok {
			if hosts, set := hostValue(host, from); set {
				named[from], value = true, hosts
			} else {
				unset = append(unset, from)
			}
		}
		given[name] = value
	}
	env = make([]string, 0, len(host)+len(given))
	for _, kv := range host {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, engineEnvPrefix) || (spec.withheldEnv != nil && spec.withheldEnv(name)) {
			if !named[name] {
				withheld = append(withheld, name)
			}
			continue
		}
		env = append(env, kv)
	}
	slices.Sort(withheld)
	slices.Sort(unset)
	return append(env, envPairs(given)...), withheld, slices.Compact(unset)
}

// envReference returns the variable an env block value names as "env:NAME". Anything
// else, such as "env:" before what is no variable name, is a plain value.
func envReference(value string) (string, bool) {
	name, ok := strings.CutPrefix(value, envReferencePrefix)
	if !ok || name == "" || name[0] >= '0' && name[0] <= '9' {
		return "", false
	}
	for _, r := range name {
		if r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') {
			return "", false
		}
	}
	return name, true
}

// hostValue returns a variable's value in a list of name=value pairs, and whether it is
// there.
func hostValue(host []string, name string) (value string, set bool) {
	for _, kv := range host {
		if value, ok := strings.CutPrefix(kv, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// roundTrip writes one request and reads until the matching response, skipping
// any server notifications or logs interleaved on the stream.
func (t *stdioTransport) roundTrip(ctx context.Context, req rpcRequest) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.readErr != nil {
		return nil, t.readErr
	}
	t.nextID++
	req.ID = t.nextID
	if err := t.write(req); err != nil {
		return nil, err
	}
	return t.readResponse(req.ID)
}

// notify writes a notification (no response is read).
func (t *stdioTransport) notify(_ context.Context, method string, params any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.readErr != nil {
		return t.readErr
	}
	return t.write(rpcRequest{Method: method, Params: params, isNotification: true})
}

// setProtocolVersion is a no-op for stdio (the version is not carried on the wire).
func (t *stdioTransport) setProtocolVersion(string) {}

// observedServerRequests returns the server-initiated messages the read loop saw
// (introspect.go stamps them onto the catalog).
func (t *stdioTransport) observedServerRequests() []serverRequestObservation {
	return t.obs.observations()
}

// Close terminates the subprocess (its whole process group on Unix) and reaps it.
// WaitDelay bounds the Wait so an unclosed pipe cannot block shutdown forever.
func (t *stdioTransport) Close() error {
	_ = t.stdin.Close()
	_ = terminate(t.cmd)
	_ = t.cmd.Wait()
	return nil
}

// write frames and writes one message (one JSON object per line, no embedded
// newlines, per the stdio transport spec — json.Marshal never emits a newline).
func (t *stdioTransport) write(req rpcRequest) error {
	b, err := req.marshal()
	if err != nil {
		return err
	}
	if _, err := t.stdin.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("mcp: write: %w", err)
	}
	return nil
}

// readResponse reads newline-delimited messages until the response to id arrives,
// skipping anything else (server notifications, log lines that parse as JSON).
// Skipped server-initiated messages are OBSERVED (never answered) — the
// deprecation-posture seam.
func (t *stdioTransport) readResponse(id int64) (json.RawMessage, error) {
	if t.readErr != nil {
		return nil, t.readErr
	}
	if t.scanner == nil {
		t.scanner = bufio.NewScanner(t.out)
		t.scanner.Buffer(make([]byte, 64*1024), maxStdioFrame+2)
	}
	for t.scanner.Scan() {
		if err := t.scanner.Err(); err != nil {
			t.readErr = fmt.Errorf("mcp: read: %w", err)
			return nil, t.readErr
		}
		line := t.scanner.Bytes()
		if len(line) > maxStdioFrame {
			t.readErr = fmt.Errorf("mcp: stdio response line exceeds %d bytes", maxStdioFrame)
			return nil, t.readErr
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		t.obs.observe(msg)
		if msg.isResponseTo(id) {
			if msg.Error != nil {
				return nil, msg.Error
			}
			return msg.Result, nil
		}
	}
	err := t.scanner.Err()
	if err == nil {
		err = io.EOF
	}
	t.readErr = fmt.Errorf("mcp: read: %w", err)
	return nil, t.readErr
}

// trimLine drops a trailing CR/LF from a read line.
func trimLine(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// envPairs renders a string map as "k=v" entries for exec.Cmd.Env.
func envPairs(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}
