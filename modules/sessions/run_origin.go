// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A SESSION'S BEARER IS USED BY ITS OWN SESSION ONLY (CS-02).
//
// A session's MCP bearer is in its environment, where no other session can read it. But a
// bearer that left it some other way (printed into a shared folder, pasted in a message)
// would be accepted from anyone who presents it, so the session MCP endpoint also asks where
// a request came from (RequestFromRun):
//
//   - A session in its network boundary reaches the engine only through its own proxy, which
//     stamps every request to the engine's control endpoints with its run's origin
//     (egress.OriginHeader) and removes that header from every other request. The origin is
//     a secret of the engine: it is in no argv, no environment and no file.
//   - A session on the host's network connects to the engine's loopback listener itself. The
//     client end of that connection must be held by a process of the run: the run's first
//     process, which the runner reports when it starts the child (LaunchSpec.OnStart), or a
//     descendant of it (connectionFromRun).
//   - A container session on the host's network (no network policy, on a host that enforces
//     SELinux) runs its processes under the runtime, not under the command the engine started.
//     They are the run's when they are members of the container's own control group: the
//     container runner names the group once, from the pid the runtime reports for the
//     container (LaunchSpec.OnContainer, run at the first request), and the group's directory
//     must name the container's id, which the runtime itself writes where the engine asked it to
//     (LaunchSpec.ContainerIDFile, --cidfile). Each request then reads the group's cgroup.procs,
//     one file, and no other process. A confined child cannot move itself into another
//     container's group: Landlock grants it no write under /sys.
//
// A native run has no control group of its own in general: a transient scope is made only for a
// run with memory or task ceilings on a host whose engine user has a user manager
// (applySessionScope); otherwise the run's processes share the engine's own group with every
// other session. So a native run's processes are those the kernel lists below its first process
// (runProcesses), which reads the run's own processes and nothing else.
//   - A remote run has no process on this server: only its stamp admits it, which the relay
//     that carries its requests from its node puts on them (RunStamp, egress.OriginHeader).
//
// Anything else is refused: another session's request (its own stamp, or its own processes),
// a terminal (its proxy stamps nothing), a process of the engine's user outside every session,
// and a run that is not running on this server.

// originBindWait is how long a request waits for the run's first process to be reported.
// The child can call the endpoint before the runner has returned from starting it.
const originBindWait = 5 * time.Second

// runOrigin is what the engine knows of where a run's requests come from.
type runOrigin struct {
	stamp  string        // the run's origin, stamped by its proxies
	remote bool          // a run on an enrolled node: no process of it is on this server
	bound  chan struct{} // closed once pid is known
	once   sync.Once
	pid    int    // the run's first process, or -1 when it could not be read
	start  uint64 // its start time, so a reused number is not the run's
	// cidFile is where the runtime writes the id of the run's container; empty for a run
	// that is not a container. cid is that id once read.
	cidFile string
	cidMu   sync.Mutex
	cid     string
	// groupOf names the container's control group (the container runner's lookup, from the
	// pid the runtime reports); group is that group's cgroupfs directory once it named one that
	// names the container's id.
	groupOf func() (string, error)
	group   string
}

// containerGroup is the cgroupfs directory of the run's container's own group: looked up once,
// at the first request that needs it (the container's program runs by then), and kept once it
// names the container's id. Empty when the run is no container or the group is not known.
func (o *runOrigin) containerGroup() string {
	id := o.containerID()
	o.cidMu.Lock()
	defer o.cidMu.Unlock()
	if o.group == "" && o.groupOf != nil && id != "" {
		if dir, err := o.groupOf(); err == nil && groupNamesContainer(dir, id) {
			o.group = dir
		}
	}
	return o.group
}

// groupNamesContainer reports whether dir, a control group's directory, is the container's own
// group: one of its path components names the container's id as a runtime names a container's
// group, never the id inside another name. podman names it libpod-<id>.scope (systemd manager)
// or libpod-<id> (cgroupfs), Docker docker-<id>.scope (systemd) or <id> under /docker (cgroupfs).
func groupNamesContainer(dir, id string) bool {
	names := map[string]bool{id: true, "libpod-" + id + ".scope": true, "libpod-" + id: true,
		"docker-" + id + ".scope": true, "docker-" + id: true}
	for _, component := range strings.Split(filepath.ToSlash(dir), "/") {
		if names[component] {
			return true
		}
	}
	return false
}

// containerID is the id of the run's container, read from cidFile the first time it is there:
// 64 hexadecimal digits, as podman and Docker write it. Empty when the run is no container or
// the runtime has not written it.
func (o *runOrigin) containerID() string {
	if o.cidFile == "" {
		return ""
	}
	o.cidMu.Lock()
	defer o.cidMu.Unlock()
	return o.readContainerID()
}

// readContainerID is containerID with cidMu held.
func (o *runOrigin) readContainerID() string {
	if o.cid == "" {
		raw, err := os.ReadFile(o.cidFile)
		if id := strings.TrimSpace(string(raw)); err == nil && containerIDPattern.MatchString(id) {
			o.cid = id
		}
	}
	return o.cid
}

var containerIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (o *runOrigin) bind(pid int) {
	o.once.Do(func() {
		o.pid = -1
		if start, ok := processStart(pid); ok && pid > 1 {
			o.pid, o.start = pid, start
		}
		close(o.bound)
	})
}

// bindRunOrigin gives a launch its origin: the stamp its proxies put on its requests to the
// engine, and the record of its first process. A remote run reports no process here (its
// runner is on the node), so only its stamp could prove it.
func (m *Module) bindRunOrigin(tenant model.TenantID, runRef string, spec *LaunchSpec) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	o := &runOrigin{stamp: hex.EncodeToString(raw), remote: spec.RunOn != "", bound: make(chan struct{})}
	spec.Origin = o.stamp
	if spec.NetworkPolicy != nil {
		spec.NetworkPolicy.Origin = o.stamp
		if spec.NetworkPolicy.PassThrough {
			// A session that keeps this server's network reaches its proxy on a loopback port
			// any process of the server reaches: the proxy serves the run's own processes only,
			// as the engine's control endpoints do, and asks the client for no secret.
			spec.NetworkPolicy.FromRun = o.heldByRun
		}
	}
	if spec.Isolation == IsolationContainer && spec.RunOn == "" {
		// The run's own directory under the data directory holds the files of its container that
		// no other session may read: the keys of its relay and its folder check, and the file
		// the runtime writes the container's id in. No confined child of another session is
		// granted it (Landlock grants a run its own files only, and the folder rule refuses the
		// data directory and every folder above it), where the engine's temporary directory may
		// lie inside a folder or a home another person is granted.
		dir, err := m.runKeyDir(runRef)
		if err != nil {
			return err
		}
		spec.KeyDir = dir
		// A name no one can guess, which the runtime creates (it refuses one that exists) and
		// the container runner removes when the container ends.
		if o.cidFile, err = keyDirFile(dir, "container", ".cid"); err != nil {
			return err
		}
		spec.ContainerIDFile = o.cidFile
		// The container runner hands over how to name the container's group once it started it.
		spec.OnContainer = func(groupOf func() (string, error)) {
			o.cidMu.Lock()
			o.groupOf = groupOf
			o.cidMu.Unlock()
		}
	}
	if spec.RunOn == "" {
		next := spec.OnStart
		spec.OnStart = func(pid int) {
			o.bind(pid)
			if next != nil {
				next(pid)
			}
		}
	}
	m.rt.origins.Store(liveKey(tenant, runRef), o)
	return nil
}

// BindLaunchOrigin gives a launch spec that was built outside this module's own launch (the
// composition root's hook-endpoint fixture, which provisions a launch with no process) the origin
// a launch through the module gets: its stamp in spec.Origin, and its first process when
// spec.OnStart is called. It admits nothing by itself: a request is still answered by
// RequestFromRun, through the stamp or from the run's own process.
func (m *Module) BindLaunchOrigin(tenant model.TenantID, runRef string, spec *LaunchSpec) error {
	return m.bindRunOrigin(tenant, runRef, spec)
}

// dropRunOrigin forgets the origin of a run whose process pid has ended; a later launch of the
// same run (a resume) has an origin of its own and keeps it.
func (rt *runtimeState) dropRunOrigin(tenant model.TenantID, runRef string, pid int) {
	key := liveKey(tenant, runRef)
	v, ok := rt.origins.Load(key)
	if !ok {
		return
	}
	o := v.(*runOrigin)
	select {
	case <-o.bound:
		if o.pid > 0 && o.pid != pid {
			return
		}
	default:
	}
	rt.origins.CompareAndDelete(key, o)
}

// RequestFromRun answers whether r, which presents the session bearer of run runRef in
// tenant, comes from that run: through the run's own proxy, or straight from one of the
// run's own processes. nil admits it. A refusal is logged once for the run, without the
// bearer, and its error names no secret.
func (m *Module) RequestFromRun(r *http.Request, tenant model.TenantID, runRef string) error {
	err := m.requestFromRun(r, tenant, runRef)
	if err != nil {
		if _, told := m.rt.foreignBearers.LoadOrStore(liveKey(tenant, runRef), true); !told {
			m.warnf("sessions: a session's bearer was presented by a caller that is not its session; refused",
				"run_ref", runRef, "reason", err.Error())
		}
	}
	return err
}

func (m *Module) requestFromRun(r *http.Request, tenant model.TenantID, runRef string) error {
	if runRef == "" {
		return errors.New("the credential names no session")
	}
	v, ok := m.rt.origins.Load(liveKey(tenant, runRef))
	if !ok {
		return errors.New("its session is not running on this server")
	}
	o := v.(*runOrigin)
	if stamps := r.Header.Values(egress.OriginHeader); len(stamps) > 0 {
		if len(stamps) == 1 && subtle.ConstantTimeCompare([]byte(stamps[0]), []byte(o.stamp)) == 1 {
			return nil
		}
		return errors.New("it came through the proxy of another session")
	}
	if o.remote {
		return errors.New("its session runs on an enrolled node, and the request carries no stamp of its relay")
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return errors.New("it did not come over a TCP connection to this engine")
	}
	client, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return errors.New("its connection has no client address")
	}
	return o.heldByRun(r.Context(), client, local.AddrPort())
}

// heldByRun answers whether the client end of a TCP connection to this engine from this host
// (client; server is the engine's end) is held by one of the run's own processes
// (connectionFromRun), once the runner has reported the run's first process. nil admits it. It
// serves the session MCP endpoint (requestFromRun) and the pass-through proxy of a session that
// keeps this server's network (egress.Policy.FromRun).
func (o *runOrigin) heldByRun(ctx context.Context, client, server netip.AddrPort) error {
	if o.remote {
		return errors.New("its session runs on an enrolled node")
	}
	timer := time.NewTimer(originBindWait)
	defer timer.Stop()
	select {
	case <-o.bound:
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("its session's first process was not reported")
	}
	if o.pid <= 1 {
		return errors.New("its session's first process could not be read")
	}
	return connectionFromRun(client, server, o.pid, o.start, o.containerGroup())
}

// RunStamp is the origin of run runRef in tenant: what a relay that carries the run's own
// requests to the engine's control endpoints stamps in egress.OriginHeader, as the run's
// proxies do (Policy.Origin). It is a secret of the engine; false when the run has no origin
// here.
func (m *Module) RunStamp(tenant model.TenantID, runRef string) (string, bool) {
	v, ok := m.rt.origins.Load(liveKey(tenant, runRef))
	if !ok {
		return "", false
	}
	return v.(*runOrigin).stamp, true
}

// runKeyDir is the run's own directory under the data directory, made when missing (0700), where
// its container's keys and id file are kept. An engine with no data directory for run files (a
// test of the module alone) keeps them in its temporary directory.
func (m *Module) runKeyDir(runRef string) (string, error) {
	roots := m.runFileRoots()
	if len(roots) == 0 {
		return os.TempDir(), nil
	}
	if runRef == "" || filepath.Base(runRef) != runRef || runRef == "." || runRef == ".." {
		return "", errors.New("sessions: the run's reference cannot name a directory")
	}
	dir := filepath.Join(roots[0], runRef)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("sessions: the run's own directory: %w", err)
	}
	return dir, nil
}

// keyDirFile is a new file name in dir that no one can guess: prefix, 16 random bytes, suffix.
// Empty dir names none.
func keyDirFile(dir, prefix, suffix string) (string, error) {
	if dir == "" {
		return "", nil
	}
	name := make([]byte, 16)
	if _, err := rand.Read(name); err != nil {
		return "", err
	}
	return filepath.Join(dir, prefix+"-"+hex.EncodeToString(name)+suffix), nil
}
