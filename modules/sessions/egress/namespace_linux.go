// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
	"github.com/olivaresai/olivares/sdk/netbind"
)

const namespaceArg = "--session-network-v1"
const containerArg = "--session-container-network-v1"
const containerExecArg = "--session-container-exec-v1"
const containerOwnExecArg = "--session-container-own-exec-v1"

const execArg = "--session-network-exec-v1"

type containerExecSpec struct {
	ManagedToolsRoot       string `json:",omitempty"`
	RefuseLauncherMismatch bool   `json:",omitempty"`
}

type helperSpec struct {
	Container bool
	Socket    string
	Preview   string
	CAPEM     []byte
	Policy    Policy
	Files     int
	ReadyFD   int
	// KeyFD is the descriptor the session's network helper on this host reads the proxy's
	// key from (relay_key.go); KeyFile is the file a container's relay reads it from.
	KeyFD   int    `json:",omitempty"`
	KeyFile string `json:",omitempty"`
	// Route is the engine's socket where the helper asks for its route to the organisation's
	// network (route_linux.go); empty when the session has none (a policy that does not open that
	// network, or no stack on the host).
	Route string `json:",omitempty"`
	Args  []string
}

// Wrap keeps the caller's confinement helper and held descriptors, and adds a
// fresh user/network namespace. WaitReady must succeed before reporting launch.
// preview is the bridge's Unix socket for DialPreview, removed with release.
func Wrap(ctx context.Context, cmd *exec.Cmd, policy Policy) (waitReady func() error, release func(), preview string, err error) {
	ds, err := destinations(policy)
	if err != nil {
		return nil, nil, "", err
	}
	p, err := startPolicyProxy(ctx, policy, ds, withCredential(policy), withControlDial(policy.ControlDial), withOrigin(policy.Origin), withOpenNetwork(policy.OpensNetwork()))
	if err != nil {
		return nil, nil, "", fmt.Errorf("session egress proxy: %w", err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		p.close()
		return nil, nil, "", err
	}
	// The proxy's key goes to the helper on a pipe of its own, written whole before the helper
	// starts (a key is far below a pipe's buffer): never a file, never argv.
	keyRead, keyWrite, err := os.Pipe()
	if err != nil {
		_ = reader.Close()
		_ = writer.Close()
		p.close()
		return nil, nil, "", err
	}
	_, err = io.WriteString(keyWrite, p.key)
	if cerr := keyWrite.Close(); err == nil {
		err = cerr
	}
	fail := func(err error) (func() error, func(), string, error) {
		_ = reader.Close()
		_ = writer.Close()
		_ = keyRead.Close()
		p.close()
		return nil, nil, "", err
	}
	if err != nil {
		return fail(err)
	}
	// The helper binds it and DialPreview dials it, each through its own route.
	preview = filepath.Join(p.dir, "pv.sock")
	req := helperSpec{Socket: p.socket, Preview: preview, CAPEM: p.caPEM, Policy: policy, Files: len(cmd.ExtraFiles), ReadyFD: 3 + len(cmd.ExtraFiles), KeyFD: 4 + len(cmd.ExtraFiles), Args: cmd.Args}
	// The session's route to the organisation's network (route_linux.go): the helper asks for it on
	// a socket of its own, and the engine attaches the host's user-mode stack to the helper's
	// namespace. A host with neither stack keeps the proxy alone (HTTP and HTTPS).
	var route *attachedRoute
	var routeListener *net.UnixListener
	closeRouteSocket := func() {}
	if routers := lookRouters(); len(routers) > 0 && policy.OpensNetwork() {
		req.Route = filepath.Join(p.dir, routeSocketName)
		l, closeSocket, err := listenUnix(ctx, req.Route, "session route")
		if err != nil {
			_ = keyRead.Close()
			_ = reader.Close()
			_ = writer.Close()
			p.close()
			return nil, nil, "", err
		}
		routeListener, closeRouteSocket = l, closeSocket
		routed := make(chan *attachedRoute, 1)
		attachCtx, stopAttach := context.WithCancel(ctx)
		go func() {
			a, err := serveRoute(attachCtx, l, p.key, routers)
			if err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("sessions: the session's route to the network failed: %v", err)
			}
			routed <- a
		}()
		defer func() {
			// The route ends with the proxy (release, below), and so does a stack still starting.
			stopRoute := func() {
				stopAttach()
				_ = routeListener.Close()
				closeRouteSocket()
				select {
				case route = <-routed:
				case <-time.After(routeTimeout + time.Second):
				}
				route.close()
			}
			if release == nil {
				stopRoute()
				return
			}
			inner := release
			release = func() { inner(); stopRoute() }
		}()
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return fail(err)
	}
	if len(cmd.Args) < 3 || cmd.Args[1] != "__olivares_confine" {
		return fail(errors.New("session egress requires the filesystem confinement helper, which this engine did not start the session under; enable session confinement (Landlock) and unprivileged user/network namespaces on the engine host"))
	}
	// The spec goes to the helper on a pipe of its own, as the key does, never in argv: the helper
	// lives in the session's process namespace for the whole session, and its command line, which
	// any process there reads in /proc, would hand the session the filesystem helper's arguments
	// (the server's protected paths and the folders it may read and write).
	specRead, specWrite, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	go func() {
		// A policy may outgrow a pipe's buffer: the helper reads while this writes. When the
		// helper never starts, closing specRead (waitReady, release) ends this write.
		_, _ = specWrite.Write(payload)
		_ = specWrite.Close()
	}()
	closeSpec := func() { _ = specRead.Close() }
	cmd.Args = []string{cmd.Path, "__olivares_confine", namespaceArg, strconv.Itoa(specFD(req.Files))}
	cmd.ExtraFiles = append(cmd.ExtraFiles, writer, keyRead, specRead)
	previewKeys.Store(preview, p.key)
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET
	cmd.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}}
	cmd.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}}
	cmd.SysProcAttr.GidMappingsEnableSetgroups = false
	// Preserve only setup capabilities across the namespace helper's exec;
	// restrictSockets drops the entire bounding/effective set before the tool.
	// Add to any the mount layer already asked for (confine.WrapMounts).
	for _, capability := range []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SETPCAP} {
		if !slices.Contains(cmd.SysProcAttr.AmbientCaps, capability) {
			cmd.SysProcAttr.AmbientCaps = append(cmd.SysProcAttr.AmbientCaps, capability)
		}
	}
	bindLow := req.Route != "" && len(loopbackNameservers(resolvConf)) > 0 // the DNS relay's port 53 (route_dns_linux.go)
	for _, d := range ds {
		ip := net.ParseIP(d.host)
		port, err := strconv.Atoi(d.port) // destinations has validated and normalized the port.
		if err == nil && port < 1024 && (d.host == "localhost" || (ip != nil && ip.IsLoopback())) {
			bindLow = true
			break
		}
	}
	if bindLow {
		cmd.SysProcAttr.AmbientCaps = append(cmd.SysProcAttr.AmbientCaps, unix.CAP_NET_BIND_SERVICE)
	}
	result := make(chan error, 1)
	started := time.Now()
	go func() {
		defer reader.Close()
		// ReadinessTimeout (proxy.go): the helper reported ready, measured on a CI host, in at most
		// 0.59 s idle, 1.43 s on 2 CPUs under load and 9.6 s on 2 CPUs under load with the race detector.
		if err := reader.SetReadDeadline(time.Now().Add(readinessTimeout)); err != nil {
			result <- fmt.Errorf("session network boundary readiness deadline: %w", err)
			return
		}
		response, err := io.ReadAll(io.LimitReader(reader, 1024))
		if errors.Is(err, os.ErrDeadlineExceeded) {
			result <- fmt.Errorf("session network boundary was not ready within %s (%q): %w", readinessTimeout, strings.TrimSpace(string(response)), err)
			return
		}
		if err != nil {
			result <- fmt.Errorf("session network boundary readiness read failed (%q): %w", strings.TrimSpace(string(response)), err)
			return
		}
		if string(response) != "ready\n" {
			reason := strings.TrimSpace(string(response))
			if reason == "" {
				reason = "helper exited before reporting readiness"
			}
			result <- fmt.Errorf("session network boundary could not be established (%q); %s", reason, boundaryRemedy(reason))
			return
		}
		result <- nil
	}()
	release = func() { _ = writer.Close(); _ = keyRead.Close(); closeSpec(); previewKeys.Delete(preview); p.close() }
	waitReady = func() error {
		_ = writer.Close()
		_ = keyRead.Close()
		closeSpec()
		select {
		case err := <-result:
			return err
		case <-ctx.Done():
			_ = reader.Close()
			return fmt.Errorf("it was not ready after %s: %w", time.Since(started).Round(time.Millisecond), ctx.Err())
		}
	}
	return waitReady, release, preview, nil
}

// DialPreview opens a connection to address (a loopback host:port) inside the
// session's network namespace, through the bridge listening on socket.
// The bridge serves the connection only after the session's key (relay_key.go), which this
// engine holds in memory for the relays it started.
func DialPreview(ctx context.Context, socket, address string) (net.Conn, error) {
	held, ok := previewKeys.Load(socket)
	if !ok {
		return nil, errors.New("session preview relay key: the relay is not one this engine started")
	}
	key := held.(string)
	c, err := unixsock.Dial(ctx, socket)
	if err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(c, "%s\n%s\n", key, address); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// Handles recognizes only the private network helper flags.
func Handles(args []string) bool {
	return len(args) > 0 && (args[0] == namespaceArg || args[0] == execArg || args[0] == containerArg || args[0] == containerExecArg || args[0] == containerOwnExecArg)
}

// RunHelper keeps the TCP bridges outside the filtered tool process. next
// enters the existing filesystem helper, which signals readiness after Landlock.
func RunHelper(args []string, next func([]string, *os.File) int) int {
	if len(args) == 2 && args[0] == containerArg {
		return runContainerHelper(args[1])
	}
	if len(args) >= 3 && (args[0] == execArg || args[0] == containerExecArg || args[0] == containerOwnExecArg) {
		fd, err := strconv.Atoi(args[1])
		if err != nil || fd < 3 {
			return 126
		}
		ready := os.NewFile(uintptr(fd), "session-egress-ready")
		defer ready.Close()
		unix.CloseOnExec(fd)
		if args[0] != containerOwnExecArg {
			if err := restrictSockets(args[0] == containerExecArg); err != nil {
				_, _ = fmt.Fprintf(ready, "socket restrictions failed: %v\n", err)
				fmt.Fprintln(os.Stderr, "olivares: session network confinement failed:", err)
				return 126
			}
		}
		if args[0] == containerExecArg || args[0] == containerOwnExecArg {
			var execSpec containerExecSpec
			toolArgv := args[2:]
			if len(args) >= 5 && args[3] == "--" {
				if err := json.Unmarshal([]byte(args[2]), &execSpec); err != nil {
					_, _ = fmt.Fprintf(ready, "container launcher configuration failed: %v\n", err)
					fmt.Fprintln(os.Stderr, "olivares: invalid container exec spec:", err)
					return 126
				}
				toolArgv = args[4:]
			}
			program, err := exec.LookPath(toolArgv[0])
			if err != nil {
				_, _ = fmt.Fprintf(ready, "container tool lookup failed: %v\n", err)
				fmt.Fprintln(os.Stderr, "olivares: container tool lookup failed:", err)
				return 126
			}
			resolved, err := confine.ResolveManagedLauncher(program, toolArgv, os.Environ(), confine.ManagedLauncherOptions{
				ManagedToolsRoot: execSpec.ManagedToolsRoot,
				RefuseOnMismatch: execSpec.RefuseLauncherMismatch,
			})
			if err != nil {
				_, _ = fmt.Fprintf(ready, "%v\n", err)
				fmt.Fprintln(os.Stderr, "olivares: container tool launcher failed:", err)
				return 126
			}
			defer resolved.Close()
			if _, err := ready.WriteString("ready\n"); err != nil {
				return 126
			}
			if err := confine.CloseExtraFDsOnExec(); err != nil {
				fmt.Fprintln(os.Stderr, "olivares: container tool descriptor cleanup failed:", err)
				return 126
			}
			if err := confine.ExecResolved(resolved); err != nil {
				fmt.Fprintln(os.Stderr, "olivares: container tool exec failed:", err)
				return 126
			}
			return 126
		}
		return next(args[2:], ready)
	}
	if len(args) != 2 || args[0] != namespaceArg {
		return 126
	}
	req, err := readHelperSpec(args[1])
	if err != nil || req.ReadyFD != 3+req.Files || req.Files < 0 || req.Files > 128 || len(req.Args) < 3 {
		return 126
	}
	ready := os.NewFile(uintptr(req.ReadyFD), "session-egress-ready")
	// Keep ownership until setup errors have been reported. On successful
	// launch serveNamespace closes this copy after passing it to the child.
	defer ready.Close()
	code, err := serveNamespace(req, ready)
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		if status, ok := exited.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return DieOfSignal(status.Signal())
		}
		return code
	}
	if err != nil {
		_, _ = fmt.Fprintf(ready, "network setup failed: %v\n", err)
		fmt.Fprintln(os.Stderr, "olivares: session network setup failed:", err)
		return 126
	}
	return code
}

// specFD is the descriptor the namespace helper reads its spec from: after the files the
// filesystem helper keeps, its readiness pipe and its key (helperSpec.ReadyFD, KeyFD).
func specFD(files int) int { return 5 + files }

// maxHelperSpec bounds what the helper reads for its spec.
const maxHelperSpec = 4 << 20

// readHelperSpec reads the spec from the descriptor its argument names, and closes it, so no
// process the helper starts inherits it.
func readHelperSpec(arg string) (helperSpec, error) {
	var req helperSpec
	fd, err := strconv.Atoi(arg)
	if err != nil || fd < 3 {
		return req, errors.New("the session network helper was not handed its spec")
	}
	f := os.NewFile(uintptr(fd), "session-network-spec")
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxHelperSpec+1))
	if err != nil {
		return req, err
	}
	if len(raw) > maxHelperSpec {
		return req, errors.New("the session network helper's spec is too large")
	}
	if req, err = decodeHelperSpec(raw, false); err != nil {
		return req, err
	}
	if fd != specFD(req.Files) {
		return req, errors.New("the session network helper's spec came on an unexpected descriptor")
	}
	return req, nil
}

// DieOfSignal ends this process by sig, so the parent that waits on a stage in
// front of a signaled child reads the signal and not an exit code. It returns
// only when it cannot (126).
func DieOfSignal(sig syscall.Signal) int {
	// Restore the kernel disposition, not Go's crash/stack-dump handler.
	// The supported Linux amd64/arm64 rt_sigaction layout uses four words.
	action := struct {
		handler, flags, restorer uintptr
		mask                     uint64
	}{}
	// RLIMIT_CORE does not prevent a piped systemd-coredump collector.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return 126
	}
	if sig != syscall.SIGKILL {
		if _, _, errno := unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&action)), 0, 8, 0, 0); errno != 0 {
			return 126
		}
	}
	if err := unix.Kill(os.Getpid(), sig); err != nil {
		return 126
	}
	// Delivery can occur on another runtime thread. Never fall through to
	// os.Exit(-1), which would turn a signal into the normal exit code 255.
	for {
		_ = unix.Pause()
	}
}

func serveNamespace(req helperSpec, ready *os.File) (int, error) {
	// Stop signals the entire owned group. Keep the bridge supervisor alive
	// while the tool flushes; its death signal must not turn TERM into KILL.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	if !req.Container {
		if err := loopbackUp(); err != nil {
			return 126, err
		}
	}
	ds, err := destinations(req.Policy)
	if err != nil {
		return 126, err
	}
	// The session's key, read before any confinement applies to this process: every relay
	// presents it to the proxy, and the preview relay serves only the engine, which holds it.
	// A container's relay reads the file the engine mounted; the helper on this host, its pipe.
	var key string
	if req.Container {
		key, err = ReadKeyFile(containerKeyFile(req))
	} else {
		key, err = readKeyFD(req.KeyFD)
	}
	if err != nil {
		return 126, fmt.Errorf("session relay key: %w", err)
	}
	// The session's route to the organisation's network, before anything of the session runs.
	if req.Route != "" && !req.Container {
		conn, lines, err := askRoute(req.Route, key)
		if err != nil {
			return 126, fmt.Errorf("session route to the network: %w", err)
		}
		defer conn.Close()
		if err := waitRouted(time.Now().Add(routeTimeout)); err != nil {
			return 126, fmt.Errorf("session route to the network: %w", err)
		}
		// The server's own networks are refused before the tool starts, and kept refused as the
		// engine reads them during the session (netguard.go, watchRefused).
		if err := allowSessionNetwork(metadataNameservers(resolvConf)); err != nil {
			return 126, fmt.Errorf("session route to the network: %w", err)
		}
		refused := &refusedRoutes{installed: map[netip.Prefix]bool{}, add: prohibitRoutes, del: liftRoutes}
		_ = conn.SetReadDeadline(time.Now().Add(routeTimeout))
		first, err := lines.ReadString('\n')
		if err == nil {
			err = refused.apply(first)
		}
		if err != nil {
			return 126, fmt.Errorf("session route to the network: the server's own networks could not be refused: %w", err)
		}
		_ = conn.SetReadDeadline(time.Time{})
		go followEngine(lines, refused)
		stopDNS, err := startDNSRelays(loopbackNameservers(resolvConf), net.JoinHostPort(routeDNS, "53"))
		if err != nil {
			return 126, fmt.Errorf("session DNS relay: %w", err)
		}
		defer stopDNS()
	}
	services, err := listenerDestinations(req.Policy.Listeners)
	if err != nil {
		return 126, err
	}
	// The relays dial the proxy for every connection the session makes. By then this helper has
	// covered what the session must not reach (ConsumeMounts, below), and the runtime directory of
	// a user with a user manager is part of it (/run/user/<uid>, for the manager's bus). The
	// engine's own runtime directory is inside that one when a person runs it as a user service
	// (RuntimeDirectory= in a user unit), so the socket's path stops leading to it: the relays
	// hold the socket itself, from before the cover. A container's relay covers nothing.
	socket := req.Socket
	if !req.Container {
		held, release, err := unixsock.Hold(req.Socket)
		if err != nil {
			return 126, fmt.Errorf("session proxy: %w", err)
		}
		defer release()
		socket = held
	}
	proxyListener, relays, err := listenSessionPorts(append(ds, services...), func(network, address string, p netbind.Policy) (net.Listener, error) {
		return netbind.Listen(context.Background(), network, address, p)
	})
	if err != nil {
		return 126, err
	}
	defer proxyListener.Close()
	go relayAccept(proxyListener, socket, key, "")
	// The preview relay never reaches the bridge's own listeners.
	own := map[string]bool{portOf(proxyListener.Addr()): true}
	for _, r := range relays {
		own[portOf(r.l.Addr())] = true
		defer r.l.Close()
		if r.d.control || r.d.scheme == "http" {
			srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: endpointRelay(socket, key, r.d)}
			defer srv.Close()
			go func(l net.Listener) {
				if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
					logRelayFailure("HTTP serve", err)
				}
			}(r.l)
		} else {
			go relayAccept(r.l, socket, key, r.d.address())
		}
	}
	if req.Preview != "" {
		// Bound in this helper's namespaces, through its own route to the relay directory.
		l, closeRoute, err := listenUnix(context.Background(), req.Preview, "preview relay")
		if err != nil {
			return 126, err
		}
		defer closeRoute() // after l.Close below
		if err := os.Chmod(req.Preview, 0o600); err != nil {
			_ = l.Close()
			return 126, err
		}
		defer l.Close()
		go previewAccept(l, key, own)
	}
	// The next stage is this stage's own image, the engine's (confine.SelfImage).
	self, err := confine.SelfImage()
	if err != nil {
		return 126, err
	}
	// The mount layer, when the launch asked for one, is applied here: this is
	// the last stage that holds the capability (the next one drops them all).
	helperArgs := req.Args
	stage := containerExecArg
	consumed := -1 // the mount layer's descriptor, closed here once read: never passed on
	var argv []string
	if !req.Container {
		var err error
		if fd, ok := confine.MountsFD(req.Args[2:]); ok {
			consumed = fd
		}
		helperArgs, err = confine.ConsumeMounts(req.Args[2:])
		if err != nil {
			return 126, err
		}
		stage = execArg
		argv = append([]string{"__olivares_confine", stage, strconv.Itoa(req.ReadyFD)}, helperArgs...)
	} else {
		if req.Policy.OwnNetwork {
			// Only the relays stand between the tool and the engine: the tool keeps
			// the runtime's own network with no proxy variable and no socket filter,
			// while still unwrapping managed launchers and closing extra descriptors.
			stage = containerOwnExecArg
		}
		execSpecBytes, err := json.Marshal(containerExecSpec{
			ManagedToolsRoot:       req.Policy.ManagedToolsRoot,
			RefuseLauncherMismatch: req.Policy.RefuseLauncherMismatch,
		})
		if err != nil {
			return 126, err
		}
		argv = append([]string{"__olivares_confine", stage, strconv.Itoa(req.ReadyFD), string(execSpecBytes), "--"}, helperArgs...)
	}
	child := exec.Command(self, argv...) // #nosec G204 -- reexecutes the engine's existing helper
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	var caFile string
	if len(req.CAPEM) != 0 {
		// TMPDIR is the runner-owned scratch grant, removed after this session.
		dir, err := os.MkdirTemp("", "proxy-trust-")
		if err != nil {
			return 126, err
		}
		defer os.RemoveAll(dir)
		caFile = filepath.Join(dir, "ca.pem")
		if err := os.WriteFile(caFile, req.CAPEM, 0o600); err != nil {
			return 126, err
		}
	}
	child.Env = os.Environ()
	if !req.Policy.OwnNetwork {
		child.Env = proxyEnvironment(child.Env, "http://"+proxyListener.Addr().String(), caFile)
	}
	// The proxy is the only way out of a child held to its listed hosts, and Node.js uses one its
	// environment names only when this is set. A value the child was given stays.
	if _, set := os.LookupEnv(nodeProxyEnv); req.Policy.ListedOnly && !set {
		child.Env = append(child.Env, nodeProxyEnv+"=1")
	}
	child.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	// Pdeathsig fires when the starting thread exits, not the process; keep
	// this goroutine on that thread for the supervisor's whole life.
	runtime.LockOSThread()
	for i := 0; i < req.Files; i++ {
		if 3+i == consumed {
			// Its number may be taken by another file of this process by now: the child gets it closed.
			child.ExtraFiles = append(child.ExtraFiles, nil)
			continue
		}
		child.ExtraFiles = append(child.ExtraFiles, os.NewFile(uintptr(3+i), "session-grant"))
	}
	child.ExtraFiles = append(child.ExtraFiles, ready)
	if err := child.Start(); err != nil {
		return 126, err
	}
	_ = ready.Close()
	for _, f := range child.ExtraFiles[:req.Files] {
		_ = f.Close()
	}
	err = child.Wait()
	if err == nil {
		return 0, nil
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return exited.ExitCode(), err
	}
	return 126, err
}

// gitCAInfoEnv is the one variable git's TLS stack reads its CA file from: its
// libcurl takes no SSL_CERT_FILE, so a session's git would refuse the proxy's
// certificate under the variables driverfacts.TrustEnv names.
const gitCAInfoEnv = "GIT_SSL_CAINFO"

// nodeProxyEnv makes Node.js (22.21, 24.5 and later) send its requests, https and fetch alike,
// through HTTP_PROXY and HTTPS_PROXY.
const nodeProxyEnv = "NODE_USE_ENV_PROXY"

// sessionLoopback is the NO_PROXY of a session in its network boundary: the loopback of the
// session's own network namespace. Only the session's own listeners are there, and the relays
// this helper binds at the engine's declared endpoints, which go through the session's proxy;
// the host's loopback is in another namespace. Without it a tool that obeys HTTP_PROXY sends a
// request for its own local server to the proxy, which refuses it. ::1 has no brackets: httpx
// (Python) reads [::1] as a host with a port and then creates no client at all, for any host.
// Python's urllib and Node's fetch match an IPv6 host only in brackets, so there a literal
// [::1] still goes to the proxy; localhost and 127.0.0.1 do not.
const sessionLoopback = "127.0.0.1,localhost,::1"

func proxyEnvironment(env []string, address, caFile string) []string {
	var out []string
	for _, value := range env {
		key, _, _ := strings.Cut(value, "=")
		if proxy, trust := driverfacts.NetworkEnv(key); !proxy && (!trust || caFile == "") && (key != gitCAInfoEnv || caFile == "") {
			out = append(out, value)
		}
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		out = append(out, name+"="+address)
	}
	out = append(out, "NO_PROXY="+sessionLoopback, "no_proxy="+sessionLoopback)
	if caFile != "" {
		for _, name := range driverfacts.TrustEnv {
			out = append(out, name+"="+caFile)
		}
		out = append(out, gitCAInfoEnv+"="+caFile)
	}
	return out
}

func loopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	request, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, request); err != nil {
		return err
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, request)
}

// relayListener is a relay the session's namespace serves: the destination it tunnels to and the
// listener bound at that destination's own loopback address and port.
type relayListener struct {
	d destination
	l net.Listener
}

// listenSessionPorts binds the listeners of a session's namespace: for each destination on a
// loopback address, that exact address and port, and then the bridge's own port, which
// HTTP_PROXY names. Local clients commonly bypass HTTP_PROXY, so the relay listens where they connect and
// tunnels only to that endpoint through the ACL. listen opens one listener; on an error every
// listener bound so far is closed.
func listenSessionPorts(ds []destination, listen func(network, address string, p netbind.Policy) (net.Listener, error)) (net.Listener, []relayListener, error) {
	var bridge net.Listener
	var relays []relayListener
	fail := func(err error) (net.Listener, []relayListener, error) {
		if bridge != nil {
			_ = bridge.Close()
		}
		for _, r := range relays {
			_ = r.l.Close()
		}
		return nil, nil, err
	}
	for _, d := range ds {
		addresses := []string{d.address()}
		ip := net.ParseIP(d.host)
		if d.host == "localhost" {
			addresses = []string{net.JoinHostPort("127.0.0.1", d.port), net.JoinHostPort("::1", d.port)}
		} else if ip == nil || !ip.IsLoopback() {
			continue
		}
		listening := false
		for _, address := range addresses {
			l, err := listen("tcp", address, netbind.Policy{Component: "sessions", Purpose: "endpoint relay"})
			if err != nil {
				// IPv6 may be disabled while an IPv4 localhost provider is valid.
				if d.host == "localhost" &&
					(errors.Is(err, unix.EAFNOSUPPORT) || errors.Is(err, unix.EADDRNOTAVAIL)) {
					continue
				}
				return fail(relayListenError(err, d.port))
			}
			listening = true
			relays = append(relays, relayListener{d: d, l: l})
		}
		if !listening {
			return fail(errors.New("no loopback address family is available"))
		}
	}
	// The bridge takes the kernel's pick only once every relay holds its port: the kernel never
	// hands out a port bound in this namespace, while a bridge bound first could take the port of
	// an engine control endpoint (itself a port the kernel picked) and fail the launch.
	var err error
	if bridge, err = listen("tcp4", "127.0.0.1:0", netbind.Policy{Component: "sessions", Purpose: "egress bridge"}); err != nil {
		return fail(err)
	}
	return bridge, relays, nil
}

func relayAccept(l net.Listener, socket, key, destination string) {
	for {
		c, err := l.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				logRelayFailure("accept", err)
			}
			return
		}
		go relayConnection(c, socket, key, destination)
	}
}

func relayConnection(client net.Conn, socket, key, destination string) {
	defer client.Close()
	dial, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	upstream, err := dialSessionProxy(dial, socket, key)
	cancel()
	if err != nil {
		logRelayFailure("dial", err)
		return
	}
	defer upstream.Close()
	var source io.Reader = upstream
	if destination != "" {
		if err := upstream.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			logRelayFailure("CONNECT deadline", err)
			return
		}
		if _, err := fmt.Fprintf(upstream, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", destination, destination); err != nil {
			logRelayFailure("CONNECT write", err)
			return
		}
		reader := bufio.NewReader(upstream)
		resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
		if err != nil {
			logRelayFailure("CONNECT response", err)
			return
		}
		if resp.StatusCode != http.StatusOK {
			log.Printf("olivares: session egress relay CONNECT failed: HTTP status %d", resp.StatusCode)
			return
		}
		if err := upstream.SetDeadline(time.Time{}); err != nil {
			logRelayFailure("CONNECT deadline reset", err)
			return
		}
		source = reader
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, client); _ = upstream.Close(); close(done) }()
	_, _ = io.Copy(client, source)
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func portOf(a net.Addr) string {
	_, port, _ := net.SplitHostPort(a.String())
	return port
}

// previewAccept serves the engine's DialPreview. Each connection presents the session's
// key on its first line and names one loopback address on its second; the bridge dials
// it inside this network namespace and copies bytes both ways. A connection without the
// key is closed: the socket is at a path any process of the engine's user can connect to.
// The engine only names a port that one of the session's own processes listens on; own
// refuses the bridge's ports anyway.
func previewAccept(l net.Listener, key string, own map[string]bool) {
	for {
		c, err := l.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				logRelayFailure("preview accept", err)
			}
			return
		}
		go previewConnection(c, key, own)
	}
}

func previewConnection(client net.Conn, key string, own map[string]bool) {
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		logRelayFailure("preview deadline", err)
		return
	}
	reader := bufio.NewReaderSize(client, 64)
	if !PresentsKey(reader, key) {
		log.Printf("olivares: session preview relay closed a connection that did not present the session's key")
		return
	}
	line, err := reader.ReadSlice('\n')
	if err != nil {
		logRelayFailure("preview request", err)
		return
	}
	address := strings.TrimSuffix(string(line), "\n")
	host, portText, err := net.SplitHostPort(address)
	port, perr := strconv.ParseUint(portText, 10, 16)
	if ip := net.ParseIP(host); err != nil || perr != nil || ip == nil || !ip.IsLoopback() || own[strconv.FormatUint(port, 10)] {
		log.Printf("olivares: session preview relay refused an address that is not a session loopback port")
		return
	}
	if err := client.SetReadDeadline(time.Time{}); err != nil {
		logRelayFailure("preview deadline reset", err)
		return
	}
	upstream, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		logRelayFailure("preview dial", err)
		return
	}
	defer upstream.Close()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, reader); _ = upstream.Close(); close(done) }()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	<-done
}

// Error text from HTTP peers can contain credentials. Keep the operation and
// trusted OS/error classes, never URLs, paths, headers or response bodies.
func logRelayFailure(operation string, err error) {
	reason := "I/O error"
	var errno syscall.Errno
	var networkError net.Error
	switch {
	case errors.As(err, &errno):
		reason = errno.Error()
	case errors.As(err, &networkError) && networkError.Timeout():
		reason = "I/O timeout"
	case errors.Is(err, io.ErrUnexpectedEOF):
		reason = "unexpected EOF"
	case errors.Is(err, io.EOF):
		reason = "EOF"
	case errors.Is(err, net.ErrClosed):
		reason = "connection closed"
	case errors.Is(err, context.Canceled):
		reason = "request canceled"
	default:
		if operation == "CONNECT response" {
			reason = "invalid HTTP response"
		}
	}
	log.Printf("olivares: session egress relay %s failed: %s", operation, reason)
}

func endpointRelay(socket, key string, d destination) http.Handler {
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "session-proxy"}),
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialSessionProxy(ctx, socket, key)
		},
		DisableKeepAlives: true,
	}
	reverse := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", d.address()
			r.Out.Host = d.address()
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			logRelayFailure("HTTP upstream", err)
			http.Error(w, "session control endpoint unavailable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forward := r.Clone(r.Context())
		forward.URL.Scheme, forward.URL.Host = "http", d.address()
		forward.Host, forward.RequestURI = d.address(), ""
		if r.Header.Get("Upgrade") != "" || !requestAllowed(forward, []destination{d}) {
			http.Error(w, destinationDeniedMessage, http.StatusForbidden)
			return
		}
		reverse.ServeHTTP(w, forward)
	})
}

// relayListenError names how to allow a refused relay port. On the Olivares Server the
// session's relay may bind only a port labeled for a local model runtime (11434, 1234,
// 8000, 8080: olivares_model_runtime_port_t); a provider on any other loopback port is
// refused until its administrator labels it, unless another service has the port. Where olivares-selinux runs alone, 1234, 8000
// and 8080 keep the base policy's types and the relay binds them while the boolean
// olivares_engine_connect_local_models is on: a refusal there names that boolean.
func relayListenError(err error, port string) error {
	if !errors.Is(err, unix.EACCES) {
		return err
	}
	switch port {
	case "1234", "8000", "8080":
		return fmt.Errorf("%w; on an SELinux host, let sessions use a local model runtime on this port: setsebool -P olivares_engine_connect_local_models on", err)
	}
	return fmt.Errorf("%w; on an SELinux host, label the port for a local model runtime: %s (if it prints a line and stops, the port belongs to another service: run the model server on another port)", err, hostcmd.LabelPort("olivares_model_runtime_port_t", port))
}

// selinuxEnforcePath reports the kernel's SELinux enforcement state ("1" enforcing, "0" permissive).
// selinuxCurrentAttrPath holds the calling thread's SELinux context. Both are variables so tests can
// stand for enforcing, permissive, unconfined or non-SELinux hosts.
var (
	selinuxEnforcePath     = "/sys/fs/selinux/enforce"
	selinuxCurrentAttrPath = "/proc/thread-self/attr/current"
)

func selinuxEnforcingAndConfined() bool {
	b, err := os.ReadFile(selinuxEnforcePath)
	if err != nil || strings.TrimSpace(string(b)) != "1" {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cur, err := os.ReadFile(selinuxCurrentAttrPath)
	if err != nil {
		return false
	}
	fields := strings.SplitN(strings.TrimRight(string(cur), "\x00\n"), ":", 4)
	return len(fields) >= 3 && fields[2] == confine.EngineDomain
}

// isArgumentRefusal reports whether a helper refused the arguments it was started with, which only
// a helper of another release than its engine does.
func isArgumentRefusal(reason string) bool {
	for _, marker := range []string{"unexpected confinement argument", "invalid explicit confinement payload", "mount layer: no valid descriptor", "mount layer: no payload"} {
		if strings.Contains(reason, marker) {
			return true
		}
	}
	return false
}

func isSELinuxBoundaryReason(reason string) bool {
	if !strings.Contains(reason, "permission denied") {
		return false
	}
	for _, marker := range []string{
		"mount layer:",
		"SELinux",
		"fscreate",
		"setexec",
		"loopback",
		"dns relay",
		"preview relay",
		"prohibit route",
		"netlink",
		"pasta",
		"seccomp",
		"landlock",
		"devpts",
	} {
		if strings.Contains(reason, marker) {
			return true
		}
	}
	return false
}

// boundaryRemedy is what the administrator does when the session's helper could not build its
// boundary. The audit command reads the logs with --input-logs: without it ausearch reads its
// standard input whenever that is not a terminal (a script, a command over ssh) and reports no
// denial while the log holds one. A helper that is not the engine's own binary (an update replaced
// it while the engine ran) names the update and the restart. A boundary «permission denied» while
// SELinux is enforcing and the engine runs in olivares_t (for example «mount layer: cover
// /etc/ssh/ssh_config.d: permission denied») names SELinux, the audit log and the policy package.
// Otherwise it names namespaces and Landlock only when this host does not give the engine one of
// them (HostBoundaryMissing): on a host that gives both, enabling them is no remedy, and it
// points to the engine's log instead.
func boundaryRemedy(reason string) string {
	if strings.Contains(reason, confine.EngineReplaced) || (isArgumentRefusal(reason) && confine.ImageReplaced()) {
		return confine.EngineReplacedRemedy
	}
	if isSELinuxBoundaryReason(reason) && selinuxEnforcingAndConfined() {
		return "SELinux enforcing policy refused the session boundary: inspect the audit log (sudo ausearch --input-logs -m AVC -ts recent) " +
			"and verify the installed policy package matches this release (rpm -q olivares-selinux)"
	}
	if missing := HostBoundaryMissing(); missing != "" {
		return "enable unprivileged user/network namespaces and Landlock on the engine host (this host does not give the engine " + missing + ")"
	}
	return HostBoundaryPresentRemedy
}

// HostBoundaryMissing says what of a session's boundary this host does not give the engine:
// unprivileged user and network namespaces, tried by cloning a child into both, with the identity
// maps a session's helper gets, whose program cannot exist (nothing runs; the clone and the maps
// are what is tried, so a container's seccomp or AppArmor refusal counts as the host's), and
// Landlock (confine.Probe). Empty when the host gives both. Asked only after a boundary failed.
func HostBoundaryMissing() string { return hostBoundaryMissing() }

// namespaceProbeProgram is under /dev/null, which is never a directory: the probe's exec always
// fails with ENOTDIR after the clone and the maps succeeded.
const namespaceProbeProgram = "/dev/null/olivares-namespace-probe"

var hostBoundaryMissing = func() string {
	var missing []string
	probe := exec.Command(namespaceProbeProgram)
	probe.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	if err := probe.Start(); err == nil {
		_ = probe.Wait()
	} else if !errors.Is(err, syscall.ENOTDIR) {
		missing = append(missing, "unprivileged user and network namespaces: "+err.Error())
	}
	if state := confine.Probe(); state.Mode != confine.ModeLandlock {
		missing = append(missing, "Landlock: "+state.Reason)
	}
	return strings.Join(missing, "; ")
}
