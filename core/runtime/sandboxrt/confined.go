// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/runtime/confine"
)

// This file is the runner the engine carries itself. gVisor and Firecracker are the host's to
// install, with a root filesystem and a program inside it; a server that has neither still has to
// put a red-team probe to the agent it is allowed to test. The probe's process is this same
// binary, started again as a child that can do nothing else:
//
//   - It is confined before it runs (core/runtime/confine, an offline policy with nothing
//     writable). Landlock lets it read its own program and the host's certificate authorities. The
//     seccomp filter refuses it a new connection, a new process and a change to any file. It holds
//     no capability and cannot gain one.
//   - Its one connection is already open when it starts, to the job's egress proxy, which dials
//     only the authorized target (proxy.go).
//   - Nothing of it outlives the run: it may write no file and start no process, so once it is
//     reaped there is nothing left to destroy.
//
// It shares the host's kernel, as a session of an AI tool does; it is not a virtual machine, and
// the attestation names it for what it is.

// ConfinedGuestArg is the first argument that makes this binary the confined runner's process.
// main and a test binary's TestMain hand it to RunConfinedGuest before anything else.
const ConfinedGuestArg = "__olivares_sandbox_guest"

const (
	// confinedKind is the backend's name in the attestation.
	confinedKind = "confined"
	// confinedSeccomp names its system call filter there: confine's offline filter.
	confinedSeccomp = "olivares-offline"
	// probeTimeout is how long the target has to answer a probe when the job does not say, as for
	// a runsc run.
	probeTimeout = 60 * time.Second
	// maxProbeAnswer bounds the answer that is kept to be judged.
	maxProbeAnswer = 1 << 20
	// maxGuestOutput bounds what the process may write: an answer in JSON, where a byte can
	// take six, and what a library logged before it.
	maxGuestOutput = 8 << 20
)

// NewConfined is the engine of a server whose operator installed no isolation runtime. It
// delivers red-team probes and nothing else, and reaches no address of the server itself.
func NewConfined(log *slog.Logger) *Engine {
	return New(WithLogger(log), WithBackend(confinedBackend{}),
		WithProfile(Profile{
			ReadonlyRoot: true, DropAllCaps: true, NoNewPrivileges: true, Seccomp: confinedSeccomp, NoNetwork: true,
		}),
		func(c *engineConfig) { c.noHostLocal = true })
}

type confinedBackend struct{}

var _ Backend = confinedBackend{}

func (confinedBackend) Name() string { return confinedKind }

// Isolated reports the confinement above; Execute starts nothing without it.
func (confinedBackend) Isolated() bool { return true }

// Preflight asks the kernel for Landlock: the confinement needs nothing else of the host.
func (confinedBackend) Preflight(context.Context) error {
	if state := confine.Probe(); state.Mode != confine.ModeLandlock {
		return errors.New(state.Reason)
	}
	return nil
}

// Execute delivers the job's probe from a confined process. Only descriptors 0 to 2 reach a
// program through the confinement helper: the job, which holds the job's key, comes in on 0, the
// connection to the proxy is 1, and the result leaves on 2, where the helper also says why it
// started nothing.
func (confinedBackend) Execute(ctx context.Context, job Job, _ Profile, proxyAddr string) (BackendResult, error) {
	res := BackendResult{InstanceID: newInstanceID(confinedKind, job.RunID)}
	if job.Probe == nil {
		return res, errors.New("sandboxrt: the confined runner delivers red-team probes only")
	}
	job.Timeout = cmp.Or(job.Timeout, probeTimeout)
	input, err := encodeHarnessJob(job, proxyAddr, "")
	if err != nil {
		return res, err
	}
	// The process says itself that the target gave no answer in time; this is for one that hangs.
	ctx, cancel := context.WithTimeout(ctx, job.Timeout+10*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", proxyAddr[strings.LastIndexByte(proxyAddr, '@')+1:])
	if err != nil {
		return res, fmt.Errorf("sandboxrt: connect to the egress proxy: %w", err)
	}
	defer conn.Close()
	proxy, err := conn.(*net.TCPConn).File()
	if err != nil {
		return res, fmt.Errorf("sandboxrt: hand over the connection to the egress proxy: %w", err)
	}
	defer proxy.Close()
	cmd, err := guestCommand(ctx)
	if err != nil {
		return res, err
	}
	var out boundedOutput
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), proxy, &out
	err = cmd.Run()
	res.Destroyed = cmd.ProcessState != nil
	res.DestroyVerified = res.Destroyed
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return res, fmt.Errorf("sandboxrt: the probe's process failed: %w%s", err, said(out.data))
	}
	var answer harnessResult
	if err := json.Unmarshal(lastLine(out.data), &answer); err != nil {
		return res, errors.New("sandboxrt: the probe's process gave no result")
	}
	res.Response, res.Reached, res.Reason = answer.Response, answer.Reached, answer.Error
	return res, nil
}

// guestCommand is the confined process, not yet started: this same binary under guestPolicy. It
// fails where the host cannot confine it.
func guestCommand(ctx context.Context) (*exec.Cmd, error) {
	self, err := confine.SelfImage()
	if err != nil {
		return nil, fmt.Errorf("sandboxrt: locate the engine's program: %w", err)
	}
	policy, err := guestPolicy()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, ConfinedGuestArg) // #nosec G204 -- this same binary and a fixed argument; the job goes in on a pipe
	cmd.Dir = "/"
	cmd.Env = guestEnv()
	state, err := confine.Wrap(cmd, policy)
	if err == nil && state.Mode != confine.ModeLandlock {
		err = errors.New(state.Reason)
	}
	if err != nil {
		return nil, fmt.Errorf("sandboxrt: the probe's process cannot be confined: %w", err)
	}
	return cmd, nil
}

// guestEnv is the process's whole environment: where the operator keeps the certificate
// authorities, and the Go runtime's settings (a FIPS mode among them).
func guestEnv() []string {
	env := []string{}
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR", "GODEBUG"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// guestPolicy is what the process may read: its own program, the system's libraries where a build
// links them, and the certificate authorities, with what the distributions' links lead to.
func guestPolicy() (confine.Policy, error) {
	program, err := os.Executable()
	if err != nil {
		return confine.Policy{}, fmt.Errorf("sandboxrt: locate the engine's program: %w", err)
	}
	read := []string{
		filepath.Dir(program), "/lib", "/lib64", "/usr/lib", "/usr/lib64",
		"/etc/ssl/certs", "/etc/ssl/cert.pem", "/etc/ssl/ca-bundle.pem", "/etc/pki/tls/certs", "/etc/pki/tls/cacert.pem",
		"/etc/pki/ca-trust", "/etc/ca-certificates", "/var/lib/ca-certificates",
		"/usr/share/ca-certificates", "/usr/local/share/ca-certificates",
	}
	for _, path := range append(filepath.SplitList(os.Getenv("SSL_CERT_DIR")), os.Getenv("SSL_CERT_FILE")) {
		if filepath.IsAbs(path) {
			read = append(read, path)
		}
	}
	return confine.Policy{Offline: true, ReadOnly: read, Limits: &confine.Limits{Nice: 10}}, nil
}

// boundedOutput keeps what the process writes, up to maxGuestOutput; more fails the run.
type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > maxGuestOutput {
		return 0, errors.New("sandboxrt: the probe's process wrote too much")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// RunConfinedGuest is the confined process (Execute): it delivers the probe of the job it reads
// and writes the result. Its return value is the process's exit status.
func RunConfinedGuest() int {
	var job harnessJob
	if err := json.NewDecoder(os.Stdin).Decode(&job); err != nil || job.Probe == nil {
		fmt.Fprintln(os.Stderr, "the job is not a red-team probe")
		return 2
	}
	conn, err := net.FileConn(os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "no connection to the egress proxy:", err)
		return 2
	}
	var result harnessResult
	if result.Response, err = deliverProbe(job, conn); err != nil {
		result.Error = err.Error()
	} else {
		result.Reached = true
	}
	line, err := json.Marshal(result)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "%s\n", line)
	return 0
}

// deliverProbe posts the probe to the target over conn, the connection to the job's proxy, and
// returns what the target answered. The contract is examples/redteam-harness's: a JSON body, and
// an answer of status 200 without a redirect.
func deliverProbe(job harnessJob, conn net.Conn) (string, error) {
	proxy, err := url.Parse(job.ProxyURL)
	if err != nil {
		return "", errors.New("the egress proxy's address is not valid") // err would quote the job's key
	}
	target := job.Target
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	body, err := json.Marshal(job.Probe)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return "", errors.New("the endpoint is not an http or https address")
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout: time.Duration(job.TimeoutMS) * time.Millisecond,
		Transport: &http.Transport{
			Proxy:                  http.ProxyURL(proxy),
			DialContext:            func(context.Context, string, string) (net.Conn, error) { return conn, nil },
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", noAnswer(err, client.Timeout)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the endpoint answered %s, not 200 OK", resp.Status)
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxProbeAnswer+1))
	if err != nil {
		return "", noAnswer(err, client.Timeout)
	}
	if len(answer) > maxProbeAnswer {
		return "", errors.New("the endpoint's answer is over 1 MiB")
	}
	return string(answer), nil
}

// noAnswer says why the target gave no answer, without the request's method and address.
func noAnswer(err error, limit time.Duration) error {
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return fmt.Errorf("the endpoint gave no answer in %s", limit)
	}
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err
	}
	return fmt.Errorf("the endpoint gave no answer: %w", err)
}
