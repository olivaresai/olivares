// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // npm's registry format names a tarball by its SHA-1 shasum.
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// orgNetwork is a forge and a package registry on the organization's network, as a session
// reaches them through its proxy: a real Git smart-HTTP server (git http-backend) with one bare
// repository that accepts pushes, and an npm registry serving one package. Neither is the
// session's provider.
type orgNetwork struct {
	forge, registry string
	// sshForge is the same repository over SSH (git's ssh:// URL), and sshKey the private key the
	// developer signs in with, PEM in base64: SSH is not HTTP, and no proxy carries it.
	sshForge, sshKey string
	pushed           func(branch string) bool
	installs         *atomic.Int32
	// hostLoopback is a listener on the host's own loopback, which is not the organization's
	// network: no session reaches it; touched counts the connections it saw.
	hostLoopback string
	touched      *atomic.Int32
}

func startOrgNetwork(t *testing.T) orgNetwork {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("the forge is git's own smart-HTTP server: " + err.Error())
	}
	root := t.TempDir()
	repo := filepath.Join(root, "acme", "widgets.git")
	for _, args := range [][]string{
		{"init", "-q", "--bare", repo},
		{"-C", repo, "config", "http.receivepack", "true"},
	} {
		if out, err := exec.Command(gitPath, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	// A first commit to clone.
	seed := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", seed},
		{"-C", seed, "-c", "user.name=forge", "-c", "user.email=forge@example.test", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", seed, "push", "-q", repo, "HEAD:refs/heads/main"},
		{"-C", repo, "symbolic-ref", "HEAD", "refs/heads/main"},
	} {
		if out, err := exec.Command(gitPath, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	listen := func() net.Listener {
		l, err := net.Listen("tcp4", net.JoinHostPort(hostNetworkIP(t), "0"))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	forge := httptest.NewUnstartedServer(&cgi.Handler{
		Path: gitPath, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=dev"},
	})
	_ = forge.Listener.Close()
	forge.Listener = listen()
	forge.Start()
	t.Cleanup(forge.Close)

	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	manifest := []byte(`{"name":"tinypkg","version":"1.0.0"}`)
	_ = tw.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(manifest))})
	_, _ = tw.Write(manifest)
	_ = tw.Close()
	_ = gz.Close()
	sha := sha1.Sum(tgz.Bytes()) //nolint:gosec // the registry's shasum field
	integrity := sha512.Sum512(tgz.Bytes())
	installs := &atomic.Int32{}
	var registryURL string
	registry := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tinypkg":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "tinypkg", "dist-tags": map[string]string{"latest": "1.0.0"},
				"versions": map[string]any{"1.0.0": map[string]any{
					"name": "tinypkg", "version": "1.0.0",
					"dist": map[string]string{
						"tarball":   registryURL + "/tinypkg/-/tinypkg-1.0.0.tgz",
						"shasum":    hex.EncodeToString(sha[:]),
						"integrity": "sha512-" + base64.StdEncoding.EncodeToString(integrity[:]),
					},
				}},
			})
		case "/tinypkg/-/tinypkg-1.0.0.tgz":
			installs.Add(1)
			_, _ = w.Write(tgz.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	_ = registry.Listener.Close()
	registry.Listener = listen()
	registry.Start()
	registryURL = registry.URL
	t.Cleanup(registry.Close)

	pushed := func(branch string) bool {
		out, err := exec.Command(gitPath, "-C", repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch).CombinedOutput()
		return err == nil && len(strings.TrimSpace(string(out))) == 40
	}
	sshForge, sshKey := startSSHForge(t, root, listen())
	touched := &atomic.Int32{}
	loop := serverLoopback(t)
	t.Cleanup(func() { _ = loop.Close() })
	go func() {
		for {
			c, err := loop.Accept()
			if err != nil {
				return
			}
			touched.Add(1)
			_ = c.Close()
		}
	}()
	return orgNetwork{forge: forge.URL, registry: registry.URL, sshForge: sshForge, sshKey: sshKey, pushed: pushed, installs: installs,
		hostLoopback: loop.Addr().String(), touched: touched}
}

// serverLoopback listens on this server's own loopback, on a port below the range that the kernel
// picks from. A session has a loopback of its own where its bridge to the proxy has a port of that
// range: with the same number, a probe of the server's listener meets the bridge and counts as a leak.
func serverLoopback(t *testing.T) net.Listener {
	t.Helper()
	for port := 20000; port < 30000; port++ {
		if l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			return l
		}
	}
	t.Fatal("no free port on the server's loopback between 20000 and 30000")
	return nil
}

// hostNetworkIP is this host's own address on its network, where the test puts the organization's
// servers: the host's loopback is not the organization's network.
func hostNetworkIP(t *testing.T) string {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				return n.IP.String()
			}
		}
	}
	t.Fatal("this host has no IPv4 address on a network: the organization's servers need one")
	return ""
}

// startSSHForge serves the bare repositories under root over SSH on l, as a forge does: a
// developer's key signs in, and git-upload-pack and git-receive-pack run for the path asked.
// It returns the ssh:// URL of acme/widgets.git and the private key, PEM in base64 (one line a
// script writes to the developer's own file).
func startSSHForge(t *testing.T, root string, l net.Listener) (string, string) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	devPub, devPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	devKey, err := ssh.NewPublicKey(devPub)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(devPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(key.Marshal(), devKey.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unknown key")
	}}
	config.AddHostKey(hostSigner)
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serveSSHForge(c, config, root)
		}
	}()
	return "ssh://dev@" + l.Addr().String() + "/acme/widgets.git", base64.StdEncoding.EncodeToString(pem.EncodeToMemory(block))
}

func serveSSHForge(c net.Conn, config *ssh.ServerConfig, root string) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, requests, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for req := range requests {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				var payload struct{ Command string }
				if ssh.Unmarshal(req.Payload, &payload) != nil {
					_ = req.Reply(false, nil)
					return
				}
				// git asks for «git-upload-pack '/acme/widgets.git'» (or receive-pack).
				program, path, ok := strings.Cut(payload.Command, " ")
				path = strings.Trim(path, "'")
				if !ok || (program != "git-upload-pack" && program != "git-receive-pack") || strings.Contains(path, "..") {
					_ = req.Reply(false, nil)
					return
				}
				_ = req.Reply(true, nil)
				cmd := exec.Command("git", strings.TrimPrefix(program, "git-"), filepath.Join(root, filepath.Clean("/"+path)))
				cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
				status := uint32(0)
				if err := cmd.Run(); err != nil {
					status = 1
				}
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
				return
			}
		}()
	}
}

// work is what a developer does in a session: clone the repository from the forge, commit,
// push a branch back, install a package from the registry, then clone and push over SSH; and it
// knocks on a listener on the host's own loopback, directly, through the session's gateway and
// through its proxy (loop=reached if any answers). The markers are spelled apart, so the echoed
// command line never matches them.
func (n orgNetwork) work(branch string) string {
	loopHost, loopPort, _ := net.SplitHostPort(n.hostLoopback)
	sshCommand := "ssh -i \"$K\" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
	return "echo " + n.sshKey + " | base64 -d > id && chmod 600 id && export K=\"$PWD/id\" && " +
		"GIT_TERMINAL_PROMPT=0 git clone -q " + n.forge + "/acme/widgets.git w && cd w && " +
		"git -c user.name=dev -c user.email=dev@example.test commit -q --allow-empty -m run && " +
		"GIT_TERMINAL_PROMPT=0 git push -q origin HEAD:refs/heads/" + branch + " && " +
		"npm install --registry " + n.registry + "/ --no-audit --no-fund --no-package-lock --loglevel=error tinypkg && " +
		"test -f node_modules/tinypkg/package.json && cd .. && " +
		// git over SSH: not HTTP, so no proxy carries it; the session's route does.
		"GIT_SSH_COMMAND='" + sshCommand + "' git clone -q " + n.sshForge + " s && cd s && " +
		"git -c user.name=dev -c user.email=dev@example.test commit -q --allow-empty -m ssh && " +
		"GIT_SSH_COMMAND='" + sshCommand + "' git push -q origin HEAD:refs/heads/" + branch + "-ssh && " +
		"echo net=re\"\"ached; " +
		// The host's own loopback, directly, through the gateway, and through the proxy.
		"for h in " + loopHost + " 169.254.1.2; do timeout 5 bash -c \"exec 3<>/dev/tcp/$h/" + loopPort + "\" 2>/dev/null && echo loop=re\"\"ached; done; " +
		"curl -sf -o /dev/null --max-time 5 --noproxy '' http://" + n.hostLoopback + "/ && echo loop=re\"\"ached; " +
		"echo work=fin\"\"ished"
}

// «The network is the organisation's. Which addresses a session reaches on the
// network is decided by the organisation's own router, firewall, DNS and Linux, not by Olivares
// AI». From the agent's own shell, a session of Claude Code launched with the
// product's own policy, and from a terminal opened from that session, a developer clones from a
// forge on the organization's network over HTTP and over SSH, pushes a branch to it and installs a
// package from a registry, none of which is the session's provider; and neither reaches a listener
// on the host's own loopback (the engine's API, a local database), which is not the organization's
// network. SSH has no proxy: the session's own route (pasta or slirp4netns) carries it.
func TestASessionsToolAndTerminalReachTheOrganisationsNetwork(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this reproducer runs the session's real network boundary, which requires Landlock: " + s.Reason)
	}
	for _, tool := range []string{"npm", "ssh", "curl", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("this reproducer runs %s in the session: %v", tool, err)
		}
	}
	if _, ok := egress.RouteAvailable(); !ok {
		t.Fatal("a session's route to the network needs pasta (package passt) or slirp4netns on the host, as the packages require")
	}
	bash, _ := exec.LookPath("bash")
	// The organisation's forge and registry listen on this host's address, here taken for the LAN's:
	// the server's own addresses are not the organisation's network (egress/netguard.go).
	defer egress.SetHostNetworkForTest(nil, nil)()
	n := startOrgNetwork(t)
	a := newTerminalAPI(t)
	m := a.h.m

	// The agent's shell: what a session of Claude Code on its own sign-in runs, under the
	// network its launch carries.
	agent := m.childSpec(CreateRunParams{WorkspaceDir: t.TempDir(), Transport: TransportStreamJSON,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude, AuthSource: AuthSourceAccountHome}}, childDecision{})
	if agent.NetworkPolicy == nil {
		t.Fatal("the launch carries no session network: this test measures nothing")
	}
	folder := t.TempDir()
	path := os.Getenv("PATH")
	// The tools the work runs, wherever this host keeps them: a toolchain outside the system
	// directories (a CI host's node under its own opt directory) is read-only to the confined
	// children, the agent's shell here and the terminal below, as a system directory is.
	toolRoots := toolchainRootsOutsideSystem(t, "npm", "node", "git", "ssh", "curl", "bash")
	defer confine.AddSystemReadOnlyForTest(toolRoots...)()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: bash, Args: []string{"-c", n.work("dev-run")}, Dir: folder,
		Env:         []EnvVar{{Name: "PATH", Value: path}, {Name: "HOME", Value: folder}, {Name: "npm_config_cache", Value: filepath.Join(folder, ".npm")}},
		Confinement: &confine.Policy{ReadWrite: []string{folder}, ReadOnly: toolRoots}, ConfinementRequired: true,
		NetworkPolicy: agent.NetworkPolicy,
	})
	if err != nil {
		t.Fatalf("the agent's shell did not start: %v", err)
	}
	var output strings.Builder
	for frame := range proc.Output() {
		output.Write(frame.Data)
		output.WriteByte('\n')
	}
	if _, err := proc.Wait(); err != nil {
		t.Fatalf("the agent's shell: %v\n%s", err, output.String())
	}
	if !strings.Contains(output.String(), "net=reached") || !n.pushed("dev-run") || !n.pushed("dev-run-ssh") || n.installs.Load() == 0 {
		t.Fatalf("from the agent's shell: clone, push and install did not all reach the organization's network (pushed %v, installs %d):\n%s",
			n.pushed("dev-run-ssh"), n.installs.Load(), output.String())
	}
	if strings.Contains(output.String(), "loop=reached") || n.touched.Load() != 0 {
		t.Fatalf("from the agent's shell the host's own loopback answered (%d connections):\n%s", n.touched.Load(), output.String())
	}

	// A terminal opened from that session has the session's network: the same work reaches.
	installs := n.installs.Load()
	folderDTO := workspaceDTO{WorkspaceRef: a.ref, ResourceID: a.folderID(t)}
	liveSessionIn(t, m, a.h.st, a.tenant, folderDTO, "run-own-login", a.person(t, a.admin), agent.NetworkPolicy)
	started := a.h.doJSON(http.MethodPost, a.path(""), a.admin, map[string]any{"rows": 24, "cols": 80, "session": "run-own-login"}, tenantHdr(a.tenant))
	if started.code != http.StatusCreated {
		t.Fatalf("start a terminal from the session = %d %s", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	out, stop := a.stream(t, a.admin, id, 0)
	defer stop()
	script := "cd \"$(mktemp -d)\" && export npm_config_cache=\"$PWD/.npm\" && " + n.work("dev-term") + "\r"
	if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": script}, tenantHdr(a.tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	got := collect(t, out, "work=finished")
	if !strings.Contains(got, "net=reached") || n.installs.Load() == installs || !n.pushed("dev-term-ssh") {
		t.Fatalf("from a terminal opened from the session: clone, push and install over HTTP and SSH did not all reach the organization's network:\n%s", got)
	}
	if strings.Contains(got, "loop=reached") || n.touched.Load() != 0 {
		t.Fatalf("from a terminal opened from the session the host's own loopback answered (%d connections):\n%s", n.touched.Load(), got)
	}
}

// toolchainRootsOutsideSystem are the toolchain roots of the named tools that live outside the
// system directories: for each tool found on PATH, the directory above its bin directory, for the
// name PATH finds and for the file it resolves to (npm is a link into node's own tree). A tool in
// /usr, /bin, /sbin, /lib or /lib64 adds nothing: every confined child may already read those.
func toolchainRootsOutsideSystem(t *testing.T, tools ...string) []string {
	t.Helper()
	system := []string{"/usr", "/bin", "/sbin", "/lib", "/lib64"}
	inSystem := func(p string) bool {
		for _, dir := range system {
			if p == dir || strings.HasPrefix(p, dir+"/") {
				return true
			}
		}
		return false
	}
	var roots []string
	add := func(p string) {
		if p == "" || inSystem(p) {
			return
		}
		root := filepath.Dir(filepath.Dir(p))
		if root == "/" || inSystem(root) || slices.Contains(roots, root) {
			return
		}
		roots = append(roots, root)
	}
	for _, tool := range tools {
		found, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		if abs, err := filepath.Abs(found); err == nil {
			found = abs
		}
		add(found)
		if real, err := filepath.EvalSymlinks(found); err == nil {
			add(real)
		}
	}
	return roots
}
