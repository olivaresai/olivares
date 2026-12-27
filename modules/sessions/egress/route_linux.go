// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// THE SESSION'S ROUTE TO THE ORGANISATION'S NETWORK.
//
// «The network is the organisation's. Which addresses a session reaches on
// the network is decided by the organisation's own router, firewall, DNS and Linux, not by Olivares
// AI.» A session keeps a network namespace of its own; a user-mode network stack routes it to the
// host's network: pasta (passt), or slirp4netns where pasta is not installed, as rootless Podman
// does. Every protocol goes out (git over SSH, a database on the LAN, raw TCP and UDP) as the
// host's own connections would, under the host's firewall and routes.
//
// The host itself is not the session's: neither stack maps an address to the host's loopback (pasta
// --no-map-gw and no -T/-U forwards; slirp4netns --disable-host-loopback), so the engine's and the
// database's local listeners are out of reach, and nothing on the host's side is forwarded in. The
// session's network is link-local, 169.254.1.0/24 (address .100, gateway .2, DNS .3, relayed by the
// stack to the host's resolver): not the user-mode stacks' customary 10.0.2.0/24, which is the very
// network a virtual machine behind QEMU's or VirtualBox's NAT has, and clear of 169.254.169.254.
//
// The HTTP(S) proxy stays in front of the tool for what it is for (proxy_open.go): the organization's
// provider key never enters the session.

const (
	routeGuestAddress = "169.254.1.100"
	routeGateway      = "169.254.1.2"
	routeNetwork      = "169.254.1.0/24"
	// routeDNS is the address inside the session where the stack answers DNS with the host's
	// resolver. A resolver the host names on its own loopback (systemd-resolved's 127.0.0.53) is
	// relayed there by the namespace helper (dnsRelay).
	routeDNS = "169.254.1.3"
	// routeSocketName is the socket in the proxy's directory where the namespace helper asks for
	// its route.
	routeSocketName = "route.sock"
	// routeTimeout bounds the stack's start: pasta returns once it has configured the namespace.
	// It ends inside ReadinessTimeout, so a stack that hangs is refused as the route's failure.
	routeTimeout = ReadinessTimeout - 15*time.Second
)

// router is a user-mode network stack this host has. lookRouters is a variable so a test can name them.
type router struct {
	kind string // "pasta" or "slirp4netns"
	path string
}

// lookRouters are the stacks this host has, in the order a session tries them: pasta first, then
// slirp4netns. A stack that cannot attach to the session's namespace gives way to the next (the
// pasta of Debian 12, from 2023, cannot open a namespace it is pointed to by process).
var lookRouters = func() []router {
	// Both stacks give the namespace a tap device: a host (or a container, run without
	// --device /dev/net/tun) that has no TUN device has no route to give.
	if info, err := os.Stat("/dev/net/tun"); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	var out []router
	for _, name := range []string{"pasta", "slirp4netns"} {
		if path, err := exec.LookPath(name); err == nil {
			out = append(out, router{kind: name, path: path})
			continue
		}
		// A service's PATH may leave /usr/bin's neighbors out; the packages install here.
		for _, dir := range []string{"/usr/bin", "/usr/local/bin"} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
				out = append(out, router{kind: name, path: path})
				break
			}
		}
	}
	return out
}

// RouteAvailable reports whether this host can route a session's namespace to its network, and the
// stack that would: what a session's network facts show.
func RouteAvailable() (string, bool) {
	rs := lookRouters()
	if len(rs) == 0 {
		return "", false
	}
	return rs[0].kind, true
}

// attachedRoute is a stack running for one session's namespace.
type attachedRoute struct {
	once sync.Once
	stop func()
}

func (a *attachedRoute) close() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		if a.stop != nil {
			a.stop()
		}
	})
}

// routeArgs is the stack's command line for the namespace of pid.
func (r router) args(pid int, pidFile string) []string {
	target := strconv.Itoa(pid)
	if r.kind == "pasta" {
		return []string{
			"--config-net", "--quiet",
			"--address", routeGuestAddress, "--netmask", "24", "--gateway", routeGateway,
			// The gateway is not the host's loopback, and nothing crosses between the two loopbacks.
			"--no-map-gw", "--tcp-ports", "none", "--udp-ports", "none", "--tcp-ns", "none", "--udp-ns", "none",
			"--dns-forward", routeDNS,
			"--pid", pidFile,
			target,
		}
	}
	return []string{
		"--configure", "--mtu=65520", "--disable-host-loopback",
		"--cidr=" + routeNetwork,
		"--ready-fd=3", "--exit-fd=4",
		"--userns-path=/proc/" + target + "/ns/user",
		target, "tap0",
	}
}

// attach starts the stack for the namespace of pid (the session's namespace helper, as the engine
// sees it) and returns once the namespace has its route.
func (r router) attach(ctx context.Context, pid int) (*attachedRoute, error) {
	ctx, cancel := context.WithTimeout(ctx, routeTimeout)
	defer cancel()
	if r.kind == "pasta" {
		// The pid file goes where the AppArmor profile passt ships (profile pasta: Debian 13, Ubuntu
		// 26.04) lets pasta write: /tmp, not the engine's runtime directory (/run/olivares under
		// its unit), where the profile refuses it and so the route. A directory of its own (0700),
		// named as the engine's other scratch in /tmp (eg-, which the SELinux policy labels for pasta
		// to write: ROUTE-05, ROUTE-06), removed once the daemon's pid is read.
		pidDir, err := os.MkdirTemp("/tmp", "eg-")
		if err != nil {
			return nil, fmt.Errorf("pasta pid file: %w", err)
		}
		defer os.RemoveAll(pidDir)
		pidFile := filepath.Join(pidDir, "route.pid")
		// pasta configures the namespace, then forks to the background and its first process exits
		// 0: its exit is the namespace's readiness. Its daemon is ended by its pid file.
		cmd := exec.CommandContext(ctx, r.path, r.args(pid, pidFile)...) // #nosec G204 -- the stack's path is looked up on this host and its arguments are built here
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("pasta: %w: %s", err, strings.TrimSpace(string(out)))
		}
		data, err := os.ReadFile(pidFile) // #nosec G304 -- the pid file pasta wrote in the proxy's own directory
		if err != nil {
			return nil, fmt.Errorf("pasta pid file: %w", err)
		}
		daemon, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || daemon <= 1 {
			return nil, fmt.Errorf("pasta pid file: %q", strings.TrimSpace(string(data)))
		}
		// A pidfd ends exactly that process, never another one that took its number.
		fd, err := unix.PidfdOpen(daemon, 0)
		if err != nil {
			return nil, fmt.Errorf("pasta: %w", err)
		}
		return &attachedRoute{stop: func() {
			_ = unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0)
			_ = unix.Close(fd)
		}}, nil
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	exitR, exitW, err := os.Pipe()
	if err != nil {
		_ = readyR.Close()
		_ = readyW.Close()
		return nil, err
	}
	cmd := exec.Command(r.path, r.args(pid, "")...) // #nosec G204 -- the stack's path is looked up on this host and its arguments are built here
	// slirp4netns ends when its exit descriptor closes: when the engine ends the route, or ends.
	cmd.ExtraFiles = []*os.File{readyW, exitR}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 4096}
	if err := cmd.Start(); err != nil {
		_ = readyR.Close()
		_ = readyW.Close()
		_ = exitR.Close()
		_ = exitW.Close()
		return nil, fmt.Errorf("slirp4netns: %w", err)
	}
	_ = readyW.Close()
	_ = exitR.Close()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	stop := func() {
		_ = exitW.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	read := make(chan error, 1)
	go func() {
		defer readyR.Close()
		b := make([]byte, 1)
		_, err := io.ReadFull(readyR, b)
		if err == nil && b[0] != '1' {
			err = fmt.Errorf("unexpected readiness %q", b)
		}
		read <- err
	}()
	select {
	case err = <-read:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		stop()
		return nil, fmt.Errorf("slirp4netns: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return &attachedRoute{stop: stop}, nil
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(b []byte) (int, error) {
	if l.n > 0 {
		k := min(len(b), l.n)
		_, _ = l.w.Write(b[:k])
		l.n -= k
	}
	return len(b), nil
}

// serveRoute answers the one namespace helper that presents the proxy's key on listener: it reads
// the helper's process from the socket's peer credentials (the kernel gives it as the engine sees
// it, whatever process namespace the helper is in), attaches the stack to that process's network
// namespace (each stack in turn until one does), and answers "routed\n" or the reasons it could not.
// Every other connection is closed unread. The returned route is ended by the caller with the proxy.
func serveRoute(ctx context.Context, listener *net.UnixListener, key string, routers []router) (*attachedRoute, error) {
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		deadline := time.Now().Add(routeTimeout)
		if conn.SetDeadline(deadline) != nil || !PresentsKey(conn, key) {
			_ = conn.Close()
			continue
		}
		raw, err := conn.SyscallConn()
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		var cred *unix.Ucred
		var credErr error
		if err := raw.Control(func(fd uintptr) {
			cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		}); err != nil || credErr != nil || cred == nil || cred.Pid <= 1 {
			_, _ = io.WriteString(conn, "the session's network helper could not be identified\n")
			_ = conn.Close()
			return nil, errors.Join(errors.New("route: no peer process"), err, credErr)
		}
		var route *attachedRoute
		var failed []error
		for _, r := range routers {
			a, err := r.attach(ctx, int(cred.Pid))
			if err == nil {
				route = a
				break
			}
			failed = append(failed, err)
		}
		if route == nil {
			err := errors.Join(failed...)
			if err == nil {
				err = errors.New("no route stack")
			}
			_, _ = fmt.Fprintf(conn, "%s\n", strings.ReplaceAll(err.Error(), "\n", " "))
			_ = conn.Close()
			return nil, err
		}
		if _, err := io.WriteString(conn, "routed\n"); err != nil {
			route.close()
			_ = conn.Close()
			return nil, err
		}
		// The connection stays: on it the engine keeps the session's namespace refused the server's
		// own networks as they are now (refusedLines), until the route ends.
		_ = conn.SetDeadline(time.Time{})
		stopWatch := make(chan struct{})
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			routeWatch(conn, routeGuards, routeWatchInterval, stopWatch)
		}()
		stopStack := route.stop
		route.stop = func() {
			close(stopWatch)
			_ = conn.Close()
			<-watched
			if stopStack != nil {
				stopStack()
			}
		}
		return route, nil
	}
}

// routeGuards is where the engine reads the server's network for the sessions' routes; one read
// serves every session within its time to live.
var routeGuards = hostGuardSource()

// routeWatch keeps a session's route refused the server's network (watchRefused); a variable so a test
// can make the engine go.
var routeWatch = func(conn net.Conn, guards *guardSource, interval time.Duration, stop <-chan struct{}) {
	watchRefused(conn, guards, interval, stop)
}

// routeWatchInterval is how often a session's route is brought up to the server's network.
var routeWatchInterval = time.Second

// refusedLine is what the engine sends the helper: the networks to refuse now, or that the server's
// network could not be read (the helper then refuses everything but the session's own network).
func refusedLine(g networkGuard, err error) string {
	if err != nil {
		return "unreadable\n"
	}
	prefixes := g.routePrefixes()
	text := make([]string, len(prefixes))
	for i, p := range prefixes {
		text[i] = p.String()
	}
	return "refuse " + strings.Join(text, " ") + "\n"
}

// watchRefused sends the helper the refused networks at once, then again each time they change,
// read every interval, until stop closes or the helper goes.
func watchRefused(conn io.Writer, guards *guardSource, interval time.Duration, stop <-chan struct{}) {
	last := ""
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if line := refusedLine(guards.current()); line != last {
			if _, err := io.WriteString(conn, line); err != nil {
				return
			}
			last = line
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// askRoute is the namespace helper's side: it asks the engine for its route on socket, waits until
// the stack has configured this namespace, and returns the connection on which the engine sends
// the networks to refuse (keepRefusing).
func askRoute(socket, key string) (net.Conn, *bufio.Reader, error) {
	ctx, cancel := context.WithTimeout(context.Background(), routeTimeout+5*time.Second)
	defer cancel()
	conn, err := unixsock.Dial(ctx, socket)
	if err != nil {
		return nil, nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(routeTimeout + 5*time.Second)); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if _, err := io.WriteString(conn, key+"\n"); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("the engine gave no route: %w", err)
	}
	if line != "routed\n" {
		_ = conn.Close()
		return nil, nil, errors.New(strings.TrimSpace(line))
	}
	return conn, r, nil
}

// everywhere are the refusals of a server whose network could not be read, or whose engine is gone:
// everything but the session's own network (its rule comes first, route_prohibit_linux.go) and its
// loopback (the local table).
var everywhere = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}

// refusedRoutes are the refusals (route_prohibit_linux.go) the helper has installed in the session's namespace.
type refusedRoutes struct {
	installed map[netip.Prefix]bool
	add, del  func([]netip.Prefix) error
}

// apply brings the installed prohibit routes to what line says: the engine's list, or everything
// when the server's network could not be read.
func (r *refusedRoutes) apply(line string) error {
	line = strings.TrimSpace(line)
	var want []netip.Prefix
	switch {
	case line == "unreadable":
		want = everywhere
	case strings.HasPrefix(line, "refuse"):
		for _, text := range strings.Fields(strings.TrimPrefix(line, "refuse")) {
			p, err := netip.ParsePrefix(text)
			if err != nil {
				return err
			}
			want = append(want, p.Masked())
		}
	default:
		return fmt.Errorf("unexpected line from the engine: %q", line)
	}
	wanted := make(map[netip.Prefix]bool, len(want))
	var add, del []netip.Prefix
	for _, p := range want {
		if !wanted[p] && !r.installed[p] {
			add = append(add, p)
		}
		wanted[p] = true
	}
	for p := range r.installed {
		if !wanted[p] {
			del = append(del, p)
		}
	}
	// Refuse first, then lift: no moment refuses less than either list.
	if err := r.add(add); err != nil {
		return err
	}
	if err := r.del(del); err != nil {
		return err
	}
	r.installed = wanted
	return nil
}

// followEngine keeps the session's refused routes what the engine says, line by line, for the
// session's life. The list is the engine's word only while the engine speaks: at the end of the
// stream (the engine gone) or on any read error, and for a list that cannot be applied, the helper
// refuses everything but the session's own network (fail closed), and stops following.
func followEngine(lines *bufio.Reader, refused *refusedRoutes) {
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			if err := refused.apply("unreadable"); err != nil {
				logRelayFailure("refused routes", err)
			}
			return
		}
		if err := refused.apply(line); err != nil {
			logRelayFailure("refused routes", err)
			_ = refused.apply("unreadable")
		}
	}
}
