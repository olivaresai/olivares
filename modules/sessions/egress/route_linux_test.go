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
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// noRoute makes this test's host one with no route stack.
func noRoute(t *testing.T) {
	t.Helper()
	saved := lookRouters
	lookRouters = func() []router { return nil }
	t.Cleanup(func() { lookRouters = saved })
}

// fakeRouter is a stand-in stack of kind that logs its arguments to the returned file. A pasta
// stand-in leaves a daemon (sleep) and writes its pid where --pid says, as pasta does, and notes the
// pid file's path and the daemon's pid beside the log (pidfile, daemon); a slirp4netns stand-in
// reports readiness on descriptor 3 and stays until descriptor 4 closes.
func fakeRouter(t *testing.T, kind string) (router, string) {
	t.Helper()
	dir := t.TempDir()
	logFile := filepath.Join(dir, "args")
	script := `#!/bin/sh
printf '%s\n' "$@" > "` + logFile + `"
`
	if kind == "pasta" {
		script += `while [ $# -gt 0 ]; do if [ "$1" = --pid ]; then pidfile=$2; fi; shift; done
sleep 60 </dev/null >/dev/null 2>&1 &
echo $! > "$pidfile"
printf '%s\n' "$pidfile" > "` + filepath.Join(dir, "pidfile") + `"
echo $! > "` + filepath.Join(dir, "daemon") + `"
`
	} else {
		script += `printf 1 >&3
exec 3>&-
cat <&4 >/dev/null
echo ended >> "` + logFile + `"
`
	}
	path := filepath.Join(dir, kind)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return router{kind: kind, path: path}, logFile
}

func readArgs(t *testing.T, file string) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// Neither stack gives the session the host's own loopback, nor forwards anything of the
// host's into the session: pasta does not map its gateway to the host and forwards no port either
// way; slirp4netns disables the host's loopback. Both give the session the same addresses.
func TestTheSessionsRouteNeverReachesTheHostsLoopback(t *testing.T) {
	pasta := strings.Join(router{kind: "pasta"}.args(4242, "/run/x.pid"), " ")
	for _, want := range []string{"--config-net", "--no-map-gw", "--tcp-ports none", "--udp-ports none", "--tcp-ns none", "--udp-ns none",
		"--address 169.254.1.100", "--gateway 169.254.1.2", "--dns-forward 169.254.1.3", "--pid /run/x.pid"} {
		if !strings.Contains(pasta, want) {
			t.Errorf("pasta %q lacks %q", pasta, want)
		}
	}
	if !strings.HasSuffix(pasta, " 4242") {
		t.Errorf("pasta %q does not target the helper's process", pasta)
	}
	slirp := strings.Join(router{kind: "slirp4netns"}.args(4242, ""), " ")
	for _, want := range []string{"--configure", "--disable-host-loopback", "--cidr=169.254.1.0/24", "--userns-path=/proc/4242/ns/user", "4242 tap0"} {
		if !strings.Contains(slirp, want) {
			t.Errorf("slirp4netns %q lacks %q", slirp, want)
		}
	}
}

// The engine attaches the stack only for the helper that presents the proxy's key, and to that
// helper's own process as the engine sees it (its socket's peer); any other connection is closed
// unanswered. Ending the route ends the stack.
func TestTheRouteIsAttachedOnlyToTheKeyedHelpersProcess(t *testing.T) {
	for _, kind := range []string{"pasta", "slirp4netns"} {
		t.Run(kind, func(t *testing.T) {
			r, logFile := fakeRouter(t, kind)
			dir := t.TempDir()
			socket := filepath.Join(dir, routeSocketName)
			l, done, err := listenUnix(t.Context(), socket, "test route")
			if err != nil {
				t.Fatal(err)
			}
			defer done()
			defer l.Close()
			key := strings.Repeat("k", sessionKeyLength)
			type served struct {
				route *attachedRoute
				err   error
			}
			result := make(chan served, 1)
			go func() {
				a, err := serveRoute(t.Context(), l, key, []router{r})
				result <- served{a, err}
			}()
			// A connection without the key is closed unanswered.
			if _, _, err := askRoute(socket, strings.Repeat("x", sessionKeyLength)); err == nil {
				t.Fatal("a helper without the proxy's key got a route")
			}
			if _, err := os.Stat(logFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the stack started for a connection without the key")
			}
			conn, lines, err := askRoute(socket, key)
			if err != nil {
				t.Fatalf("the keyed helper: %v", err)
			}
			// The engine sends the networks to refuse at once.
			if first, err := lines.ReadString('\n'); err != nil || !strings.HasPrefix(first, "refuse ") || !strings.Contains(first, "169.254.169.254/32") {
				t.Fatalf("the engine's first line = %q, %v", first, err)
			}
			defer conn.Close()
			got := <-result
			if got.err != nil {
				t.Fatal(got.err)
			}
			args := readArgs(t, logFile)
			target := strconv.Itoa(os.Getpid())
			if kind == "pasta" && args[len(args)-1] != target || kind == "slirp4netns" && !slices.Contains(args, target) {
				t.Fatalf("stack arguments %q do not target the helper's process %s", args, target)
			}
			var daemon int
			if kind == "pasta" {
				data, err := os.ReadFile(filepath.Join(filepath.Dir(logFile), "daemon"))
				if err != nil {
					t.Fatal(err)
				}
				daemon, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			got.route.close()
			deadline := time.Now().Add(5 * time.Second)
			for {
				var ended bool
				if kind == "pasta" {
					ended = errors.Is(unix.Kill(daemon, 0), unix.ESRCH) || zombie(daemon)
				} else {
					ended = slices.Contains(readArgs(t, logFile), "ended")
				}
				if ended {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("ending the route left the stack running")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func zombie(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	_, rest, ok := strings.Cut(string(data), ") ")
	return ok && strings.HasPrefix(rest, "Z")
}

// A stack that fails names its reason to the helper, which fails the session's start with it.
// pasta writes its pid file where the AppArmor profile passt ships (profile pasta, Debian 13 and
// Ubuntu 26.04) lets it write: /tmp, the user's home under /home or /run/user/<uid>. The engine's
// runtime directory, /run/olivares under its unit, is none of them, and there the profile refused
// the file (apparmor="DENIED" operation="mknod" profile="pasta" name="/run/olivares/eg-.../route.pid")
// and with it every session's route. The pid file goes in a directory of its own in /tmp, named as
// the engine's other scratch there (eg-, which the SELinux policy labels for pasta to write), and
// that directory is gone once the engine has read the daemon's pid.
func TestPastasPidFileIsWhereItsAppArmorProfileLetsItWrite(t *testing.T) {
	r, logFile := fakeRouter(t, "pasta")
	a, err := r.attach(t.Context(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(logFile), "pidfile"))
	if err != nil {
		t.Fatal(err)
	}
	pidFile := strings.TrimSpace(string(data))
	if ok, _ := regexp.MatchString(`^/tmp/eg-[^/]+/route\.pid$`, pidFile); !ok {
		t.Fatalf("pasta's pid file %q is not in a directory of its own in /tmp named eg-*", pidFile)
	}
	if _, err := os.Stat(filepath.Dir(pidFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pid file's directory %s is left behind (%v)", filepath.Dir(pidFile), err)
	}
}

func TestAFailedRouteNamesItsReason(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pasta")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'Couldn'\\''t open user namespace' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, routeSocketName)
	l, done, err := listenUnix(t.Context(), socket, "test route")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	defer l.Close()
	key := strings.Repeat("k", sessionKeyLength)
	go func() { _, _ = serveRoute(t.Context(), l, key, []router{{kind: "pasta", path: path}}) }()
	_, _, err = askRoute(socket, key)
	if err == nil || !strings.Contains(err.Error(), "open user namespace") {
		t.Fatalf("helper's reason = %v", err)
	}
}

// A stack that cannot attach to the session's namespace gives way to the next one the host has: the
// pasta of Debian 12 cannot open a namespace it is pointed to by process, and slirp4netns can.
func TestAStackThatCannotAttachGivesWayToTheNext(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "pasta")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\necho 'Couldn'\\''t open user namespace' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	slirp, logFile := fakeRouter(t, "slirp4netns")
	socket := filepath.Join(dir, routeSocketName)
	l, done, err := listenUnix(t.Context(), socket, "test route")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	defer l.Close()
	key := strings.Repeat("k", sessionKeyLength)
	result := make(chan *attachedRoute, 1)
	go func() {
		a, _ := serveRoute(t.Context(), l, key, []router{{kind: "pasta", path: broken}, slirp})
		result <- a
	}()
	conn, _, err := askRoute(socket, key)
	if err != nil {
		t.Fatalf("the helper got no route although slirp4netns attaches: %v", err)
	}
	defer conn.Close()
	route := <-result
	if route == nil {
		t.Fatal("no route returned")
	}
	defer route.close()
	if args := readArgs(t, logFile); !slices.Contains(args, strconv.Itoa(os.Getpid())) {
		t.Fatalf("slirp4netns arguments %q do not target the helper", args)
	}
}

// Wrap asks for a route only for a session with a network and a host with a stack; the DNS relays'
// port 53 is the only capability it adds, wherever the host's resolver is: the session's resolver
// asks its own loopback once it cannot read the host's file.
func TestWrapAsksForARouteOnlyWhenTheSessionHasANetwork(t *testing.T) {
	r, _ := fakeRouter(t, "pasta")
	saved, savedConf := lookRouters, resolvConf
	t.Cleanup(func() { lookRouters, resolvConf = saved, savedConf })
	lookRouters = func() []router { return []router{r} }
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	resolvConf = conf
	for _, tc := range []struct {
		name     string
		policy   Policy
		resolver string
		route    bool
		bindLow  bool
	}{
		{"online, resolver on the host's loopback", Policy{Providers: []string{"https://198.51.100.1"}}, "nameserver 127.0.0.53\n", true, true},
		{"online, resolver on the network", Policy{Providers: []string{"https://198.51.100.1"}}, "nameserver 192.0.2.53\n", true, true},
		{"offline", Policy{Offline: true}, "nameserver 127.0.0.53\n", false, false},
		{"held to its listed hosts", Policy{Providers: []string{"https://198.51.100.1"}, ListedOnly: true}, "nameserver 127.0.0.53\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(conf, []byte(tc.resolver), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/true", "__olivares_confine", "--")
			wait, release, _, err := Wrap(t.Context(), cmd, tc.policy)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			// The helper's spec comes on its own pipe (specFD), the last descriptor handed on.
			raw, err := io.ReadAll(cmd.ExtraFiles[len(cmd.ExtraFiles)-1])
			if err != nil {
				t.Fatal(err)
			}
			var spec helperSpec
			if err := json.Unmarshal(raw, &spec); err != nil {
				t.Fatal(err)
			}
			if got := spec.Route != ""; got != tc.route {
				t.Errorf("route asked = %v, want %v", got, tc.route)
			}

			if got := slices.Contains(cmd.SysProcAttr.AmbientCaps, unix.CAP_NET_BIND_SERVICE); got != tc.bindLow {
				t.Errorf("CAP_NET_BIND_SERVICE = %v, want %v", got, tc.bindLow)
			}
			_, _ = cmd.ExtraFiles[len(cmd.ExtraFiles)-3].WriteString("ready\n") // the readiness pipe, before the key and the spec
			if err := wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A session that ends while its stack is still starting ends the stack too, instead of waiting for
// the stack's own deadline.
func TestReleaseEndsAStackThatIsStillStarting(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	path := filepath.Join(dir, "pasta")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n: > '"+started+"'\nexec sleep 300\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := lookRouters
	t.Cleanup(func() { lookRouters = saved })
	lookRouters = func() []router { return []router{{kind: "pasta", path: path}} }
	cmd := exec.Command("/bin/true", "__olivares_confine", "--")
	_, release, preview, err := Wrap(t.Context(), cmd, Policy{Providers: []string{"https://198.51.100.1"}})
	if err != nil {
		t.Fatal(err)
	}
	key, ok := previewKeys.Load(preview)
	if !ok {
		t.Fatal("Wrap kept no session key")
	}
	go func() { _, _, _ = askRoute(filepath.Join(filepath.Dir(preview), routeSocketName), key.(string)) }()
	for end := time.Now().Add(testHangBound); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the stack never started")
		}
	}
	began := time.Now()
	release()
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("the release waited %s for a stack that was still starting", took)
	}
}

// A resolver the host names on its own loopback is answered inside the session by the helper's
// relay, which passes each query, over UDP and over TCP, to the stack's DNS address and the answer
// back; a resolver on the network is not relayed.
func TestTheSessionsDNSRelayPassesQueriesToTheStack(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(conf, []byte("# a comment\nnameserver 127.0.0.53\nnameserver 192.0.2.1\nnameserver ::1\noptions edns0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loopbackNameservers(conf); !slices.Equal(got, []string{"127.0.0.53:53", "[::1]:53"}) {
		t.Fatalf("loopback nameservers = %q", got)
	}
	// The stack's DNS: echoes each query reversed, over UDP and TCP, on one port. The TCP port is
	// held while UDP binds the same number; one another test holds for UDP is left for a new one.
	var udp net.PacketConn
	var tcp net.Listener
	for attempt := 1; ; attempt++ {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		pc, err := net.ListenPacket("udp4", l.Addr().String())
		if err == nil {
			udp, tcp = pc, l
			break
		}
		_ = l.Close()
		if !errors.Is(err, unix.EADDRINUSE) || attempt == 10 {
			t.Fatal(err)
		}
	}
	defer udp.Close()
	defer tcp.Close()
	upstream := udp.LocalAddr().String()
	reverse := func(b []byte) []byte { r := slices.Clone(b); slices.Reverse(r); return r }
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(reverse(buf[:n]), from)
		}
	}()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			b, _ := io.ReadAll(c)
			_, _ = c.Write(reverse(b))
			_ = c.Close()
		}
	}()
	// A resolver that does not answer comes first: nothing listens on its port.
	const silent = "127.0.0.1:1"
	// The relay on a free loopback port (port 53 needs the capability the helper holds). The relay
	// binds the port for UDP and for TCP, and a port free when probed can be taken in between by
	// another test's connection: the relay is started again on a new port, a few times at most.
	var relay string
	var stop func()
	for attempt := 1; ; attempt++ {
		probe, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		relay = probe.Addr().String()
		_ = probe.Close()
		if stop, err = startDNSRelays([]string{relay}, func() []string { return []string{silent, upstream} }); err == nil {
			break
		}
		if !errors.Is(err, unix.EADDRINUSE) || attempt == 10 {
			t.Fatal(err)
		}
	}
	defer stop()
	c, err := net.Dial("udp4", relay)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("query")); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, 64)
	n, err := c.Read(answer)
	if err != nil || string(answer[:n]) != "yreuq" {
		t.Fatalf("UDP answer %q, %v", answer[:n], err)
	}
	s, err := (&net.Dialer{}).DialContext(context.Background(), "tcp4", relay)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = s.Write([]byte("stream"))
	_ = s.(*net.TCPConn).CloseWrite()
	got, err := io.ReadAll(s)
	if err != nil || string(got) != "maerts" {
		t.Fatalf("TCP answer %q, %v", got, err)
	}
}

// NetworkManager renames a new resolv.conf over the old one while a session runs, and the session may
// not read the new file: its resolver then asks 127.0.0.1, where the helper sends each query to the
// nameservers the file names at that moment, in the file's order.
func TestTheFallbackNameserverFollowsTheHostsResolvConf(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	for _, tc := range []struct {
		name, content string
		want          []string
	}{
		{"at the start", "nameserver 192.0.2.1\n", []string{"192.0.2.1:53", "169.254.1.3:53"}},
		{"new nameservers", "search example.com\nnameserver 192.0.2.2\nnameserver 2001:db8::2\n", []string{"192.0.2.2:53", "[2001:db8::2]:53", "169.254.1.3:53"}},
		{"a loopback one first", "nameserver 127.0.0.53\nnameserver 192.0.2.3\nnameserver ::1\n", []string{"169.254.1.3:53", "192.0.2.3:53"}},
		{"none", "search example.com\n", []string{"169.254.1.3:53"}},
	} {
		if err := os.WriteFile(conf+".new", []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(conf+".new", conf); err != nil {
			t.Fatal(err)
		}
		if got := currentResolvers(conf); !slices.Equal(got, tc.want) {
			t.Errorf("%s: resolvers = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The networks a session's route is refused: link-local and the metadata services, the server's own
// addresses (not its loopback, which the session never shares) and its container networks.
func TestTheRouteIsRefusedTheServersOwnNetworks(t *testing.T) {
	// Every address the server holds, its link-local ones included (an IPv6 fe80 address
	// pasta reaches on its interface, an IPv4 one inside the session's own 169.254.1.0/24), and never
	// its loopback, which the session does not share.
	g := networkGuard{
		own: []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8::7"),
			netip.MustParseAddr("fe80::7"), netip.MustParseAddr("169.254.1.7"), netip.MustParseAddr("::1")},
		private: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")},
	}
	var got []string
	for _, p := range g.routePrefixes() {
		got = append(got, p.String())
	}
	want := []string{"169.254.0.0/16", "fe80::/10",
		"169.254.169.254/32", "fd00:ec2::254/128", "fd00:ec2::23/128", "fd20:ce::254/128",
		"fd00:c1::a9fe:a9fe/128", "fd00:a9fe:a9fe::1/128", "fd00:42::42/128", "100.100.100.200/32", "100.96.0.96/32", "168.63.129.16/32", "192.0.0.192/32",
		"192.0.2.7/32", "2001:db8::7/128", "fe80::7/128", "169.254.1.7/32", "172.18.0.0/16"}
	if !slices.Equal(got, want) {
		t.Fatalf("refused networks %q, want %q", got, want)
	}
}

// The helper keeps the prohibit routes what the engine last said: it refuses what is new before it
// lifts what is gone, and refuses everything but the session's own network while the server's
// network cannot be read.
func TestTheRefusedRoutesFollowTheEngine(t *testing.T) {
	var added, lifted []string
	note := func(to *[]string) func([]netip.Prefix) error {
		return func(ps []netip.Prefix) error {
			for _, p := range ps {
				*to = append(*to, p.String())
			}
			return nil
		}
	}
	r := &refusedRoutes{installed: map[netip.Prefix]bool{}, add: note(&added), del: note(&lifted)}
	step := func(line string, wantAdded, wantLifted []string) {
		t.Helper()
		added, lifted = nil, nil
		if err := r.apply(line); err != nil {
			t.Fatal(err)
		}
		slices.Sort(added)
		slices.Sort(lifted)
		if !slices.Equal(added, wantAdded) || !slices.Equal(lifted, wantLifted) {
			t.Fatalf("%q: added %q lifted %q, want %q and %q", line, added, lifted, wantAdded, wantLifted)
		}
	}
	step("refuse 169.254.0.0/16 192.0.2.7/32\n", []string{"169.254.0.0/16", "192.0.2.7/32"}, nil)
	// DHCP gave the server another address: the new one is refused, the old one lifted.
	step("refuse 169.254.0.0/16 192.0.2.9/32\n", []string{"192.0.2.9/32"}, []string{"192.0.2.7/32"})
	// A Docker network created during the session.
	step("refuse 169.254.0.0/16 192.0.2.9/32 172.20.0.0/16\n", []string{"172.20.0.0/16"}, nil)
	// The server's network could not be read: everything but the session's own network.
	step("unreadable\n", []string{"0.0.0.0/0", "::/0"}, []string{"169.254.0.0/16", "172.20.0.0/16", "192.0.2.9/32"})
	step("refuse 169.254.0.0/16\n", []string{"169.254.0.0/16"}, []string{"0.0.0.0/0", "::/0"})
	if err := r.apply("anything else"); err == nil {
		t.Fatal("an unknown line was applied")
	}
}

// The engine sends the helper the refused networks at once, again when the server's network changes,
// and «unreadable» when it cannot be read; nothing while it stays the same.
func TestTheEngineKeepsTheRouteRefusedAsTheServerChanges(t *testing.T) {
	var mu sync.Mutex
	g, readErr := networkGuard{own: []netip.Addr{netip.MustParseAddr("192.0.2.7")}}, error(nil)
	source := &guardSource{ttl: time.Nanosecond, read: func() (networkGuard, error) {
		mu.Lock()
		defer mu.Unlock()
		return g, readErr
	}}
	engine, helper := net.Pipe()
	defer helper.Close()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { watchRefused(engine, source, 5*time.Millisecond, stop); close(done) }()
	lines := bufio.NewReader(helper)
	next := func() string {
		t.Helper()
		_ = helper.SetReadDeadline(time.Now().Add(2 * time.Second))
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	if line := next(); !strings.Contains(line, "192.0.2.7/32") || !strings.Contains(line, "169.254.169.254/32") {
		t.Fatalf("first line %q", line)
	}
	mu.Lock()
	g = networkGuard{own: []netip.Addr{netip.MustParseAddr("192.0.2.9")}}
	mu.Unlock()
	if line := next(); !strings.Contains(line, "192.0.2.9/32") || strings.Contains(line, "192.0.2.7/32") {
		t.Fatalf("after the server's address changed: %q", line)
	}
	mu.Lock()
	readErr = errors.New("netlink: no buffer space")
	mu.Unlock()
	if line := next(); line != "unreadable\n" {
		t.Fatalf("after a failed read: %q", line)
	}
	close(stop)
	_ = engine.Close()
	<-done
}

// The helper's list is the engine's word, and an engine that is gone or a connection that
// fails says nothing more: on end of stream or any read error the helper refuses everything but the
// session's own network, never keeping the last list in force.
func TestTheHelperRefusesEverythingWhenTheEngineGoes(t *testing.T) {
	for _, end := range []string{"end of stream", "read error"} {
		t.Run(end, func(t *testing.T) {
			installed := map[netip.Prefix]bool{}
			r := &refusedRoutes{installed: map[netip.Prefix]bool{},
				add: func(ps []netip.Prefix) error {
					for _, p := range ps {
						installed[p] = true
					}
					return nil
				},
				del: func(ps []netip.Prefix) error {
					for _, p := range ps {
						delete(installed, p)
					}
					return nil
				}}
			engine, helper := net.Pipe()
			done := make(chan struct{})
			go func() { followEngine(bufio.NewReader(helper), r); close(done) }()
			_, _ = io.WriteString(engine, "refuse 169.254.0.0/16 192.0.2.7/32\n")
			if end == "end of stream" {
				_ = engine.Close()
			} else {
				_ = helper.SetReadDeadline(time.Now().Add(50 * time.Millisecond)) // the read fails, the engine still there
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the helper did not stop following the engine")
			}
			for _, p := range everywhere {
				if !installed[p] {
					t.Errorf("after %s, %s is not refused: %v", end, p, installed)
				}
			}
			_ = engine.Close()
			_ = helper.Close()
		})
	}
}

// Of the session's own network, a rule keeps routed only the stack's DNS,
// 169.254.1.3 port 53: not the gateway (reached as a next hop, by ARP, needing no rule), not any
// other address of 169.254.1.0/24, which the network refusal (169.254.0.0/16) and, once the engine is
// gone, the refusal of everything then cover.
func TestOnlyTheStacksDNSIsKeptRoutedInTheSessionNetwork(t *testing.T) {
	if sessionAllowance.prefix != netip.MustParsePrefix("169.254.1.3/32") || sessionAllowance.port != 53 {
		t.Fatalf("the session's allowance is %v port %d, want 169.254.1.3/32 port 53", sessionAllowance.prefix, sessionAllowance.port)
	}
	for _, p := range append(slices.Clone(everywhere), netip.MustParsePrefix("169.254.0.0/16")) {
		for _, a := range []string{"169.254.1.2", "169.254.1.7", "169.254.1.100"} {
			if addr := netip.MustParseAddr(a); p.Addr().Is4() && !p.Contains(addr) {
				t.Errorf("%s does not refuse %s", p, a)
			}
		}
	}
}

// The refusal of everything has a priority of its own. The kernel takes a rule with no
// destination length (0.0.0.0/0, ::/0) for the same rule as any other of its priority and action,
// on add (EEXIST) and on delete; at the networks' priority, adding it failed as a duplicate of
// 169.254.0.0/16 and lifting the others left nothing (measured on the Server image).
func TestTheRefusalOfEverythingHasAPriorityOfItsOwn(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		want   uint32
	}{
		{"169.254.1.7/32", rulePrefSingle}, {"fe80::7/128", rulePrefSingle},
		{"169.254.0.0/16", rulePrefNetwork}, {"fe80::/10", rulePrefNetwork}, {"172.18.0.0/16", rulePrefNetwork},
		{"0.0.0.0/0", rulePrefEverywhere}, {"::/0", rulePrefEverywhere},
	} {
		if got := rulePref(netip.MustParsePrefix(tc.prefix)); got != tc.want {
			t.Errorf("%s at priority %d, want %d", tc.prefix, got, tc.want)
		}
	}
	for _, p := range everywhere {
		if rulePref(p) == rulePrefNetwork || rulePref(p) == rulePrefSingle || rulePref(p) == rulePrefSession {
			t.Errorf("%s shares a priority with another refusal", p)
		}
	}
	if fraDportRange != 24 {
		t.Errorf("FRA_DPORT_RANGE is 24 in linux/fib_rules.h, not %d (22 is FRA_IP_PROTO)", fraDportRange)
	}
}
