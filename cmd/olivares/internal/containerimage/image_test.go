// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package containerimage installs the official container image the way a person does, on the
// Docker of the machine the test runs on: it builds Dockerfile.release around this tree's
// engine, runs the README's `docker run` block, reaches https on 8443 by this host's name with
// the server's own authority, creates the first administrator, backs the server up and restores
// it into a second, fresh server with INSTALL.md's commands, opens a data volume that the Debian
// image of the release candidates wrote, and runs the image rootless under podman.
//
// It runs where OLIVARES_TEST_CONTAINER_RUNTIME=docker says a Docker daemon is there (the
// pull-request check's Go legs), as the other real-container tests do, and needs the network
// for the images' packages. Rootless podman runs where an ordinary user's login with a systemd
// user session has it: the machine OLIVARES_TEST_PODMAN_SSH names as ssh's arguments (for
// example `-F <config> podman-host`), else this machine when its own user is such a login.
// Where neither is, that subtest says so and is skipped: podman nested in a container gets no
// delegated cgroup, so nothing else could stand in for it.
package containerimage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// The inputs, as literal paths from this package's directory: the image recipe and the documents
// whose blocks are run, and the recipe of the Debian image this one replaces.
var (
	releaseRecipe  = filepath.Join("..", "..", "..", "..", "packaging", "container", "Dockerfile.release")
	installDoc     = filepath.Join("..", "..", "..", "..", "INSTALL.md")
	contextScript  = filepath.Join("..", "..", "..", "..", "scripts", "assemble-runtime-context.sh")
	repoRoot       = filepath.Join("..", "..", "..", "..")
	engineModule   = filepath.Join("..", "..")
	debianRecipe   = filepath.Join("testdata", "Dockerfile.debian")
	nativePackages = filepath.Join("..", "..", "..", "..", "packaging", "nfpm", "packages.json")
)

const (
	adminEmail    = "it@larkspur-freight.test"
	adminPassword = "container-journey-admin-1"
	memberEmail   = "dispatch@larkspur-freight.test"
	memberPass    = "container-journey-member-1"
)

type images struct {
	alma, debian string
	// host stands in for the machine a person runs the documented host commands on (INSTALL.md's
	// sudo lines): AlmaLinux 10, the image's own base, with the tools such a host has (openssl).
	host      string
	engineSHA string
	ctx       string
}

// TestTheGuideHasTheDockerBlock needs no Docker: a change of INSTALL.md that hides the block from
// readmeBlock shows here at once, and not only after TestTheOfficialImage has built its images.
func TestTheGuideHasTheDockerBlock(t *testing.T) {
	readmeBlock(t, "olivares-image-test", "olivares-image-test-data", "127.0.0.1::8443", "127.0.0.1::8444")
}

func TestTheOfficialImage(t *testing.T) {
	if os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME") != "docker" {
		t.Skip("OLIVARES_TEST_CONTAINER_RUNTIME is not docker: this test needs a Docker daemon")
	}
	img := buildImages(t)

	t.Run("the image is AlmaLinux 10 with the runtime the agent tools need", func(t *testing.T) { imageFacts(t, img) })
	t.Run("the image keeps its contracts", func(t *testing.T) { imageContracts(t, img) })
	t.Run("ssh reads its configuration as a confined session sees it", func(t *testing.T) { sshInUserNamespace(t, img) })
	t.Run("an interactive terminal shell reads the image's shell profile", func(t *testing.T) { terminalProfile(t, img) })

	// The three journeys run side by side; the images are removed after the last.
	for name, journey := range map[string]func(*testing.T, images){
		"J1: README run, https by name, first administrator, backup restored on a second server": firstJourney,
		"a data volume of the Debian image opens in this image":                                  debianVolume,
		"rootless podman runs the image":                                                         rootlessPodman,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			journey(t, img)
		})
	}
}

// buildImages builds the engine and both images once: this tree's Dockerfile.release and, for
// the volume it must open, the Debian recipe of the release candidates (testdata).
func buildImages(t *testing.T) images {
	t.Helper()
	tag := fmt.Sprintf("olivares-image-test:%d-%d", os.Getpid(), time.Now().UnixNano())
	img := images{alma: tag + "-alma", debian: tag + "-debian", host: tag + "-host", ctx: t.TempDir()}
	start := time.Now()
	// Stamped as every release build is (scripts/build-ldflags.sh, RELEASE-VERSION): an unstamped
	// engine writes a backup that no restore accepts, and J1 restores one.
	stamp, err := exec.Command("sh", filepath.Join(repoRoot, "scripts", "build-ldflags.sh")).Output()
	if err != nil {
		t.Fatalf("the version stamps: %v", err)
	}
	build := exec.Command("go", "build", "-trimpath", "-ldflags", strings.TrimSpace(string(stamp)), "-o", filepath.Join(img.ctx, "olivares"), ".")
	build.Dir = engineModule
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the engine: %v\n%s", err, out)
	}
	engine, err := os.ReadFile(filepath.Join(img.ctx, "olivares"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(engine)
	img.engineSHA = hex.EncodeToString(sum[:])
	script, err := filepath.Abs(contextScript)
	if err != nil {
		t.Fatal(err)
	}
	command(t, repoRoot, "bash", script, img.ctx, "NOTICE")
	t.Logf("engine %s built in %s", img.engineSHA, time.Since(start).Round(time.Second))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, b := range []struct{ recipe, tag string }{{releaseRecipe, img.alma}, {debianRecipe, img.debian}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			begin := time.Now()
			out, err := exec.Command("docker", "build", "--pull", "-f", b.recipe, "-t", b.tag, img.ctx).CombinedOutput()
			if err != nil {
				errs[i] = fmt.Errorf("docker build -f %s: %v\n%s", b.recipe, err, tail(out, 60))
				return
			}
			size, _ := exec.Command("docker", "image", "inspect", "--format", "{{.Size}}", b.tag).Output()
			t.Logf("image %s (%s): built in %s, %s bytes", b.tag, b.recipe, time.Since(begin).Round(time.Second), strings.TrimSpace(string(size)))
		}()
	}
	wg.Wait()
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", "-f", img.alma, img.debian, img.host).Run() })
	recipe, err := os.ReadFile(releaseRecipe)
	if err != nil {
		t.Fatal(err)
	}
	base := regexp.MustCompile(`(?m)^FROM --platform=linux/amd64/v2 (\S+) AS base-amd64$`).FindSubmatch(recipe)
	if base == nil {
		t.Fatalf("%s names no amd64 base image", releaseRecipe)
	}
	hostBuild := exec.Command("docker", "build", "-t", img.host, "-")
	hostBuild.Stdin = strings.NewReader("FROM " + string(base[1]) + "\nRUN dnf -y -q install openssl && dnf clean all\n")
	if out, err := hostBuild.CombinedOutput(); err != nil {
		t.Fatalf("build the host stand-in: %v\n%s", err, tail(out, 40))
	}
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	return img
}

func imageFacts(t *testing.T, img images) {
	out := docker(t, "run", "--rm", "--entrypoint", "/bin/bash", img.alma, "-c", `set -e
. /etc/os-release; echo "os=$ID $VERSION_ID"
echo "glibc=$(rpm -q --qf '%{arch}' glibc)"
id
echo "node=$(node --version) npm=$(npm --version) npx=$(npx --version)"
git --version
python3 -m venv /tmp/venv && /tmp/venv/bin/python3 -c 'print("venv ok")'
/usr/lib/olivares/markitdown/bin/python3 -c 'import markitdown; print("markitdown ok")'
gh --version | head -n 1
htop --version | head -n 1
ncat --version 2>&1 | head -n 1
vim --version | head -n 1
uv --version
test -x /usr/libexec/openssh/sftp-server && echo "sftp-server ok"
command -v ssh curl jq less ps ip tar gzip unshare pasta slirp4netns`)
	want := []string{"os=almalinux 10.", "uid=65532(olivares) gid=65532(olivares)", "node=v24.", "git version", "venv ok",
		"markitdown ok", "gh version", "htop 3.", "Ncat: Version", "VIM - Vi IMproved", "uv 0.13.5", "sftp-server ok"}
	if runtime.GOARCH == "amd64" {
		want = append(want, "glibc=x86_64_v2")
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("the image's runtime lacks %q:\n%s", w, out)
		}
	}
	t.Logf("runtime:\n%s", out)

	// The container is the rpm route's system: every package the rpm requires or recommends
	// is in it (packaging/nfpm/packages.json, the rpm's own list).
	var nfpm struct {
		Nfpms []struct {
			ID        string
			Overrides map[string]struct{ Depends, Recommends []string }
		}
	}
	raw, err := os.ReadFile(nativePackages)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &nfpm); err != nil {
		t.Fatal(err)
	}
	var wanted []string
	for _, n := range nfpm.Nfpms {
		if n.ID == "olivares-nfpm" {
			wanted = append(slices.Clone(n.Overrides["rpm"].Depends), n.Overrides["rpm"].Recommends...)
		}
	}
	if len(wanted) == 0 {
		t.Fatal("packages.json names no rpm dependency")
	}
	// A rich dependency «(X if Y)» asks for X only where Y is installed, «(X unless Y)» only
	// where it is not, and «(A or B)» asks for either alternative, as rpm itself reads it
	// (`rpm -q --whatprovides` takes one plain capability name at a time).
	ifRe := regexp.MustCompile(`^\((.+?) if (\S+)\)$`)
	orRe := regexp.MustCompile(`^\((\S+) or (\S+)\)$`)
	unlessRe := regexp.MustCompile(`^\((\S+) unless (\S+)\)$`)
	var plain []string
	for _, w := range wanted {
		if m := ifRe.FindStringSubmatch(w); m != nil {
			if exec.Command("docker", "run", "--rm", "--entrypoint", "rpm", img.alma, "-q", "--whatprovides", m[2]).Run() == nil {
				plain = append(plain, m[1])
			} else {
				t.Logf("%s: the image holds no %s, so the rpm asks nothing of it", w, m[2])
			}
			continue
		}
		if m := unlessRe.FindStringSubmatch(w); m != nil {
			switch {
			case m[1] == "olivares-documents":
				t.Logf("%s: the image builds that package's converter in place, and the runtime above ran it", w)
			case exec.Command("docker", "run", "--rm", "--entrypoint", "rpm", img.alma, "-q", "--whatprovides", m[2]).Run() == nil:
				t.Logf("%s: the image holds %s, so the rpm asks nothing of it", w, m[2])
			default:
				plain = append(plain, m[1])
			}
			continue
		}
		if m := orRe.FindStringSubmatch(w); m != nil {
			switch {
			case exec.Command("docker", "run", "--rm", "--entrypoint", "rpm", img.alma, "-q", "--whatprovides", m[1]).Run() == nil:
				t.Logf("%s: satisfied by %s", w, m[1])
				plain = append(plain, m[1])
			case exec.Command("docker", "run", "--rm", "--entrypoint", "rpm", img.alma, "-q", "--whatprovides", m[2]).Run() == nil:
				t.Logf("%s: satisfied by %s", w, m[2])
				plain = append(plain, m[2])
			default:
				t.Errorf("the image lacks what the rpm requires or recommends (%s): neither %s nor %s is installed", w, m[1], m[2])
			}
			continue
		}
		plain = append(plain, w)
	}
	wanted = plain
	if out, err := exec.Command("docker", append([]string{"run", "--rm", "--entrypoint", "rpm", img.alma, "-q", "--whatprovides"}, wanted...)...).CombinedOutput(); err != nil {
		t.Errorf("the image lacks what the rpm requires or recommends (%v): %v\n%s", wanted, err, out)
	}
}

// imageContracts holds what every documented command and existing volume relies on.
func imageContracts(t *testing.T, img images) {
	var cfg []struct {
		Config struct {
			User         string
			Env          []string
			Entrypoint   []string
			Cmd          []string
			WorkingDir   string
			Volumes      map[string]any
			ExposedPorts map[string]any
			Labels       map[string]string
			Healthcheck  struct{ Test []string }
		}
	}
	if err := json.Unmarshal([]byte(docker(t, "image", "inspect", img.alma)), &cfg); err != nil || len(cfg) != 1 {
		t.Fatalf("docker image inspect: %v", err)
	}
	c := cfg[0].Config
	check := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	check("User", c.User, "65532:65532")
	check("WorkingDir", c.WorkingDir, "/var/lib/olivares")
	check("Volumes", keys(c.Volumes), "[/var/lib/olivares]")
	check("ExposedPorts", keys(c.ExposedPorts), "[8443/tcp 8444/tcp]")
	check("Cmd", c.Cmd, "[serve --data-dir /var/lib/olivares]")
	check("Healthcheck", c.Healthcheck.Test, "[CMD /usr/local/bin/olivares readyz --data-dir=/var/lib/olivares --timeout=3s]")
	if n := len(c.Entrypoint); n == 0 || c.Entrypoint[n-1] != "/usr/local/bin/olivares" {
		t.Errorf("Entrypoint %v does not end in the engine", c.Entrypoint)
	}
	for _, e := range []string{"HOME=/var/lib/olivares/home", "OLIVARES_DATA_DIR=/var/lib/olivares"} {
		if !strings.Contains(strings.Join(c.Env, "\n"), e) {
			t.Errorf("Env lacks %s: %v", e, c.Env)
		}
	}
	check("label ai.olivares.image.cpu-floor.amd64", c.Labels["ai.olivares.image.cpu-floor.amd64"], "x86-64-v2")
	got := strings.Fields(docker(t, "run", "--rm", "--entrypoint", "sha256sum", img.alma, "/usr/local/bin/olivares"))
	if len(got) == 0 || got[0] != img.engineSHA {
		t.Errorf("the image's engine is %v, not the binary it was built around (%s)", got, img.engineSHA)
	}
	for _, f := range []string{"/usr/share/olivares/olivares-sessions.json", "/usr/share/olivares/olivares-sessions.conf",
		"/usr/share/doc/olivares/LICENSE", "/usr/share/doc/olivares/NOTICE"} {
		docker(t, "run", "--rm", "--entrypoint", "test", img.alma, "-s", f)
	}
	owner := docker(t, "run", "--rm", "--entrypoint", "stat", img.alma, "-c", "%u:%g %a %n", "/var/lib/olivares", "/var/lib/olivares/home", "/backups")
	for _, w := range []string{"65532:65532 700 /var/lib/olivares\n", "65532:65532 700 /var/lib/olivares/home\n", "65532:65532 700 /backups"} {
		if !strings.Contains(owner, w) {
			t.Errorf("seeded directories:\n%s\nwant %q", owner, w)
		}
	}
	// The build leaves no tool cache behind: uv's cache of the documents converter's install is
	// not part of the image. Read as root, since /root is closed to the image's user.
	if out := docker(t, "run", "--rm", "--user", "0", "--entrypoint", "/bin/sh", img.alma, "-c",
		`if [ -e /root/.cache ]; then find /root/.cache -maxdepth 2; else echo "no build cache"; fi`); !strings.Contains(out, "no build cache") {
		t.Errorf("the image ships a build cache in /root/.cache:\n%s", out)
	}
}

// sshInUserNamespace runs ssh as a confined session sees its configuration: in the session's user
// namespace root's files belong to nobody, and ssh refuses an included file that is owned neither
// by root nor by the user running it. The files are given to nobody and ssh runs as the image's
// user, which is that view without a user namespace (a host may refuse unprivileged ones).
func sshInUserNamespace(t *testing.T, img images) {
	out := docker(t, "run", "--rm", "--user", "0", "--entrypoint", "/bin/sh", img.alma, "-c",
		`chown -R 65534:65534 /etc/ssh && ls -l /etc/ssh/ssh_config && su -s /bin/sh -c '
id -u
ssh -G example.org | grep -E "^(hashknownhosts|sendenv|gssapiauthentication) "
HTTPS_PROXY=http://127.0.0.1:3128 ssh -G example.org | grep "^proxycommand"' olivares`)
	for _, w := range []string{"65532\n", "hashknownhosts yes", "gssapiauthentication yes", "sendenv LANG", "proxycommand ncat --proxy"} {
		if !strings.Contains(out, w) {
			t.Errorf("ssh with its configuration owned by nobody: want %q in\n%s", w, out)
		}
	}
}

// terminalProfile starts the shell the way a person's terminal starts it (modules/sessions
// terminal.go: /bin/bash -l, interactive on its terminal, TERM and HOME as the engine sets them)
// in a home made the way the engine makes a person's: empty, under the accounts root of the data
// directory, private to its owner (accounthome).
func terminalProfile(t *testing.T, img images) {
	root, err := accounthome.Root("/var/lib/olivares", "")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := accounthome.Person{Tenant: "demo", User: "u-ana"}.HomeRelative()
	if err != nil {
		t.Fatal(err)
	}
	home := path.Join(root, rel)
	made := fmt.Sprintf("install -d -m %#o %s && install -d -m %#o %s && cd %s && exec env HOME=%s /bin/bash -l -i -c 'type ll; type vi'",
		accounthome.ParentMode, path.Dir(home), accounthome.HomeMode, home, home, home)
	out := docker(t, "run", "--rm", "-t", "-e", "TERM=xterm-256color", "-e", "COLORTERM=truecolor",
		"--entrypoint", "/bin/sh", img.alma, "-c", made)
	for _, w := range []string{"ll is aliased to `ls -alF'", "vi is aliased to `vim'"} {
		if !strings.Contains(out, w) {
			t.Errorf("terminal shell: want %q in\n%s", w, out)
		}
	}
}

func firstJourney(t *testing.T, img images) {
	work := t.TempDir()
	host := hostName(t)
	s1 := startREADME(t, img.alma, work, "s1")
	waitReady(t, s1)
	assertPID1Reaps(t, s1)
	ca := trustByName(t, s1, host)
	createMember(t, s1, setupAdministrator(t, s1))

	// INSTALL.md, Docker, «Back up and restore»: the server's directories and passphrase, then the
	// backup and its verification while the server runs.
	blocks := installBackupBlocks(t)
	srv1 := filepath.Join(work, "machine1")
	runDocBlock(t, img, work, blocks[0], s1, srv1)
	runDocBlock(t, img, work, blocks[1], s1, srv1)

	// The backup cannot be read without its passphrase.
	wrong := filepath.Join(work, "wrong-passphrase")
	if err := os.WriteFile(wrong, []byte("not the passphrase of this backup\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "run", "--rm", "-v", filepath.Join(srv1, "srv", "olivares-backups")+":/backups:ro",
		"-v", wrong+":/wrong:ro", "--entrypoint", "olivares", img.alma, "dr", "verify", "--in", "/backups/olivares-dr.drbundle",
		"--passphrase-file", "/wrong").CombinedOutput(); err == nil {
		t.Errorf("dr verify with another passphrase succeeded:\n%s", out)
	}

	// The second machine: a new server started with the README block, the bundle and passphrase
	// copied to it, then the restore.
	s2 := startREADME(t, img.alma, work, "s2")
	waitReady(t, s2)
	srv2 := filepath.Join(work, "machine2")
	for _, f := range []string{filepath.Join(srv1, "srv", "olivares-backups", "olivares-dr.drbundle"), filepath.Join(srv1, "srv", "olivares-dr", "passphrase")} {
		asRoot(t, img, work, fmt.Sprintf("cp %s %s/ && chmod 0644 %s/%s", f, work, work, filepath.Base(f)))
	}
	runDocBlock(t, img, work, blocks[2], s2, srv2)
	runDocBlock(t, img, work, blocks[3], s2, srv2)
	waitReady(t, s2)
	login(t, s2, adminEmail, adminPassword)
	login(t, s2, memberEmail, memberPass)
	// The backup carries the server's own authority: the restored server serves the certificate
	// every browser already trusts.
	if got := trustByName(t, s2, host); got != ca {
		t.Errorf("the restored server's authority %s is not the backed-up server's %s", got, ca)
	}
}

func debianVolume(t *testing.T, img images) {
	work := t.TempDir()
	host := hostName(t)
	s := startREADME(t, img.debian, work, "deb")
	waitReady(t, s)
	ca := trustByName(t, s, host)
	createMember(t, s, setupAdministrator(t, s))
	docker(t, "rm", "-f", s.name)
	// The same block, the same volume, the new image.
	s = startREADMEOn(t, img.alma, work, "deb-alma", s.volume)
	waitReady(t, s)
	login(t, s, adminEmail, adminPassword)
	login(t, s, memberEmail, memberPass)
	if got := trustByName(t, s, host); got != ca {
		t.Errorf("the server's authority changed with the image: %s, was %s; every browser would have to trust it again", got, ca)
	}
}

// rootlessPodman runs the README block with podman for docker, as an ordinary user of a machine
// whose podman is rootless: the machine OLIVARES_TEST_PODMAN_SSH names, reached with ssh as that
// user, else this machine when its own user is one, in a login with a systemd user session
// (`loginctl enable-linger`), which gives rootless podman the delegated cgroup `podman top`
// reads. Podman nested in a container gets none.
func rootlessPodman(t *testing.T, img images) {
	var shell []string
	switch dest := strings.Fields(os.Getenv("OLIVARES_TEST_PODMAN_SSH")); {
	case len(dest) > 0:
		shell = append(append([]string{"ssh", "-o", "BatchMode=yes"}, dest...), "bash -euo pipefail -s")
	case localRootlessPodman():
		shell = []string{"bash", "-euo", "pipefail", "-s"}
	default:
		t.Skip("OLIVARES_TEST_PODMAN_SSH names no machine and this machine's user has no rootless podman in a systemd user session: rootless podman runs where an ordinary user's login has it (the variable's value is ssh's arguments, such as `-F <config> <host>`)")
	}
	ssh := func(stdin io.Reader, script string) ([]byte, error) {
		cmd := exec.Command(shell[0], shell[1:]...)
		cmd.Stdin = io.MultiReader(strings.NewReader(script+"\n"), stdin)
		return cmd.CombinedOutput()
	}
	work := t.TempDir()
	archive := filepath.Join(work, "image.tar")
	docker(t, "save", "-o", archive, img.alma)
	if err := os.Chmod(archive, 0o644); err != nil {
		t.Fatal(err)
	}
	run := fmt.Sprintf("olivares-image-test-%d-%d", os.Getpid(), time.Now().UnixNano()%1e6)
	volume := run + "-data"
	block := strings.ReplaceAll(readmeBlock(t, run, volume, "127.0.0.1::8443", "127.0.0.1::8444"), "docker ", "podman ")
	// The archive goes to the machine first; the script then runs in the user's home there and
	// leaves nothing behind: the container, its volume, the image and the archive are removed.
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if out, err := ssh(f, fmt.Sprintf(`mkdir -m 0700 "$HOME/%s" && exec cat > "$HOME/%s/image.tar"`, run, run)); err != nil {
		t.Fatalf("copy the image to the podman machine: %v\n%s", err, out)
	}
	script := fmt.Sprintf(`cd "$HOME/%s"
img=%s
trap 'podman rm -f %s >/dev/null 2>&1; podman volume rm -f %s >/dev/null 2>&1; podman rmi -f "$img" >/dev/null 2>&1; cd; rm -rf "$HOME/%s"' EXIT
podman load -q -i image.tar >/dev/null
%s
for i in $(seq 1 100); do
  podman exec %s olivares readyz --server=https://127.0.0.1:8443 --ca-cert=/var/lib/olivares/public/tls.crt --timeout=3s >/dev/null 2>&1 && break
  sleep 2
done
podman exec %s olivares readyz --server=https://127.0.0.1:8443 --ca-cert=/var/lib/olivares/public/tls.crt --timeout=3s
echo "rootless=$(podman info --format '{{.Host.Security.Rootless}}')"
podman exec %s id
podman top %s user huser comm
`, run, img.alma, run, volume, run, block, run, run, run, run)
	out, err := ssh(strings.NewReader(""), script)
	if err != nil {
		t.Fatalf("rootless podman: %v\n%s", err, tail(out, 60))
	}
	for _, w := range []string{"rootless=true", "uid=65532(olivares) gid=65532(olivares)"} {
		if !strings.Contains(string(out), w) {
			t.Errorf("rootless podman: want %q in\n%s", w, out)
		}
	}
	t.Logf("rootless podman:\n%s", tail(out, 20))
}

// localRootlessPodman reports whether this machine's own user runs podman rootless under systemd,
// the cgroup manager a systemd user session gives it: what rootlessPodman needs from a machine.
func localRootlessPodman() bool {
	out, err := exec.Command("podman", "info", "--format", "{{.Host.Security.Rootless}} {{.Host.CgroupManager}}").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true systemd"
}

// server is one container started by the README block.
type server struct {
	name, volume, port string
	started            time.Time
	logs               func() string
}

func startREADME(t *testing.T, image, work, label string) *server {
	return startREADMEOn(t, image, work, label, "")
}

// startREADMEOn runs the README's Docker block from the seccomp profile's extraction to its
// `docker run`, as written, with this run's own container, volume and loopback ports.
func startREADMEOn(t *testing.T, image, work, label, volume string) *server {
	t.Helper()
	unique := fmt.Sprintf("olivares-image-test-%d-%s-%d", os.Getpid(), label, time.Now().UnixNano()%1e6)
	s := &server{name: unique, volume: volume}
	if s.volume == "" {
		s.volume = unique + "-data"
	}
	block := readmeBlock(t, s.name, s.volume, "127.0.0.1::8443", "127.0.0.1::8444")
	dir := filepath.Join(work, label)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", block)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "img="+image)
	s.started = time.Now()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the README block (%s): %v\n%s", label, err, out)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("docker logs %s:\n%s", s.name, tail([]byte(s.logs()), 80))
		}
		_ = exec.Command("docker", "rm", "-f", s.name).Run()
		_ = exec.Command("docker", "volume", "rm", "-f", s.volume).Run()
	})
	s.logs = func() string { out, _ := exec.Command("docker", "logs", s.name).CombinedOutput(); return string(out) }
	s.readPort(t)
	return s
}

// readPort reads the loopback port Docker gives the container's 8443. The port is published
// without a host port, so Docker picks one each time the container starts: after INSTALL.md's
// `docker stop` and `docker start` the server answers on a new one.
func (s *server) readPort(t *testing.T) {
	t.Helper()
	addr := strings.TrimSpace(docker(t, "port", s.name, "8443/tcp"))
	_, port, err := net.SplitHostPort(strings.Split(addr, "\n")[0])
	if err != nil {
		t.Fatalf("docker port %s: %q", s.name, addr)
	}
	s.port = port
}

// readmeBlock is INSTALL.md's Docker block from the profile extraction on, with the run's names.
// The lines before it fetch and verify the published image, and this test has its own image: of
// those, the line that pulls is compared whole, Docker Hub first and then ghcr.io.
func readmeBlock(t *testing.T, name, volume, httpsPort, grpcPort string) string {
	t.Helper()
	body, err := os.ReadFile(installDoc)
	if err != nil {
		t.Fatal(err)
	}
	// A fence holds no backtick, so [^`] stays inside the one that pulls the image.
	m := regexp.MustCompile("```sh\n[^`]*\nimg=docker\\.io/olivaresai/olivares:\\$tag && \\{ docker pull \\$img \\|\\| \\{ img=ghcr\\.io/olivaresai/olivares:\\$tag && docker pull \\$img; \\}; \\} &&\n[^`]*?\n(docker run --rm --entrypoint cat \"\\$img\" /usr/share/olivares/olivares-sessions.json[^`]*?serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares)\n```").FindSubmatch(body)
	if m == nil {
		t.Fatal("INSTALL.md has no Docker block from the profile extraction to `serve`")
	}
	block := string(m[1])
	for _, r := range []struct{ old, new string }{
		{"--name olivares ", "--name " + name + " "},
		{"-p 8443:8443 -p 8444:8444", "-p " + httpsPort + " -p " + grpcPort},
		{"-v olivares-data:/var/lib/olivares", "-v " + volume + ":/var/lib/olivares"},
		// The AppArmor branch loads a profile into the host's AppArmor with sudo; a test on a
		// shared host does not, and these servers start no session.
		{"if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then", "if false; then"},
	} {
		if !strings.Contains(block, r.old) {
			t.Fatalf("INSTALL.md's Docker block lost %q:\n%s", r.old, block)
		}
		block = strings.Replace(block, r.old, r.new, 1)
	}
	return block
}

func (s *server) client(serverName string, roots *x509.CertPool) *http.Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", s.port))
		},
		TLSClientConfig: &tls.Config{ServerName: serverName, RootCAs: roots, InsecureSkipVerify: roots == nil},
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

func waitReady(t *testing.T, s *server) {
	t.Helper()
	s.readPort(t)
	c := s.client("localhost", nil)
	deadline := time.Now().Add(240 * time.Second)
	for {
		resp, err := c.Get("https://localhost/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				t.Logf("%s ready %s after its start", s.name, time.Since(s.started).Round(100*time.Millisecond))
				s.started = time.Now()
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: no ready /readyz in 240 s (last: %v)\n%s", s.name, err, tail([]byte(s.logs()), 60))
		}
		time.Sleep(time.Second)
	}
}

// trustByName downloads the server's authority as the /trust page offers it, then opens the
// server by this host's full name, the name the README declares, trusting only that authority.
// It returns the authority's SHA-256.
func trustByName(t *testing.T, s *server, host string) string {
	t.Helper()
	resp, err := s.client("localhost", nil).Get("https://localhost/v1/server/ca.crt")
	if err != nil {
		t.Fatalf("download the server's authority: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	block, _ := pem.Decode(body)
	if resp.StatusCode != http.StatusOK || block == nil {
		t.Fatalf("GET /v1/server/ca.crt: %d %q", resp.StatusCode, body)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(body)
	resp, err = s.client(host, roots).Get("https://" + host + "/readyz")
	if err != nil {
		t.Fatalf("https://%s:8443 with the server's authority: %v\n(the README declares OLIVARES_PUBLIC_URL=https://$(hostname -f):8443)", host, err)
	}
	resp.Body.Close()
	if _, err := s.client("not-this-server.invalid", roots).Get("https://not-this-server.invalid/readyz"); err == nil {
		t.Errorf("the server's certificate is accepted for a name it was never given")
	}
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}

func call(t *testing.T, s *server, method, path, token string, in any) (int, map[string]any) {
	t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, "https://localhost"+path, body)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client("localhost", nil).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		out["raw"] = string(raw)
	}
	return resp.StatusCode, out
}

// setupAdministrator creates the first administrator with the setup token the server printed,
// as the browser's first run does, and returns the organization's tenant.
func setupAdministrator(t *testing.T, s *server) string {
	t.Helper()
	var token string
	for i := 0; i < 60 && token == ""; i++ {
		token = regexp.MustCompile(`olst_[A-Za-z0-9]+`).FindString(s.logs())
		if token == "" {
			time.Sleep(time.Second)
		}
	}
	if token == "" {
		t.Fatalf("%s printed no setup token:\n%s", s.name, tail([]byte(s.logs()), 40))
	}
	code, out := call(t, s, "POST", "/v1/setup", "", map[string]string{"token": token, "email": adminEmail, "password": adminPassword})
	tenant := findTenant(out["organization"])
	if (code != 200 && code != 201) || tenant == "" {
		t.Fatalf("POST /v1/setup: %d %v", code, out)
	}
	return tenant
}

func login(t *testing.T, s *server, email, password string) string {
	t.Helper()
	code, out := call(t, s, "POST", "/v1/auth/login", "", map[string]string{"email": email, "password": password})
	token, _ := out["token"].(string)
	if code != 200 || token == "" {
		t.Fatalf("%s: sign in as %s: %d %v", s.name, email, code, out)
	}
	return token
}

// createMember adds a person to the administrator's organization, as an editor: Community gives
// every built-in role but member, which is Business's.
func createMember(t *testing.T, s *server, tenant string) {
	t.Helper()
	token := login(t, s, adminEmail, adminPassword)
	if code, out := call(t, s, "POST", "/v1/users", token, map[string]any{"email": memberEmail, "password": memberPass, "tenant": tenant, "role": "editor"}); code != 200 && code != 201 {
		t.Fatalf("POST /v1/users: %d %v", code, out)
	}
	login(t, s, memberEmail, memberPass)
}

func findTenant(v any) string {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range []string{"tenant_id", "tenant"} {
			if s, ok := x[k].(string); ok && s != "" {
				return s
			}
		}
		for _, child := range x {
			if s := findTenant(child); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range x {
			if s := findTenant(child); s != "" {
				return s
			}
		}
	}
	return ""
}

// assertPID1Reaps leaves an orphan behind and checks that PID 1, the image's init, reaps it.
func assertPID1Reaps(t *testing.T, s *server) {
	t.Helper()
	comm := strings.TrimSpace(docker(t, "exec", s.name, "cat", "/proc/1/comm"))
	if comm != "catatonit" {
		t.Errorf("PID 1 is %q, want the image's init catatonit", comm)
	}
	out := docker(t, "exec", s.name, "/bin/sh", "-c", `/bin/sh -c 'sleep 1 & exit 0'; sleep 3; ps -eo stat=,comm= | grep -c '^Z' || true`)
	if strings.TrimSpace(out) != "0" {
		t.Errorf("zombies left after an orphan exited: %s", out)
	}
}

// installBackupBlocks are INSTALL.md's four bash blocks of «Back up and restore» (Docker): the
// server's directories and passphrase; backup and verify; the second machine's directories and
// files; the restore.
func installBackupBlocks(t *testing.T) []string {
	t.Helper()
	body, err := os.ReadFile(installDoc)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(body, []byte("**Back up and restore.** The server keeps its data in the `olivares-data` volume"))
	if i < 0 {
		t.Fatal("INSTALL.md has no container «Back up and restore»")
	}
	var blocks []string
	for _, m := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllSubmatch(body[i:], 4) {
		blocks = append(blocks, string(m[1]))
	}
	if len(blocks) != 4 {
		t.Fatalf("INSTALL.md's container backup has %d bash blocks, want 4", len(blocks))
	}
	return blocks
}

// runDocBlock runs one documented block on this machine, as one script: its commands as written,
// with the machine's /srv under the test's directory, the run's container and volume names and
// the restore's operator and reason filled in. A `sudo` command runs as root in a container of
// the image, with the test's directory at the same path, since the test runs as no root user.
func runDocBlock(t *testing.T, img images, work, block string, s *server, machine string) {
	t.Helper()
	srv := filepath.Join(machine, "srv")
	if err := os.MkdirAll(srv, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { asRoot(t, img, work, "rm -rf "+machine) })
	text := strings.ReplaceAll(block, "\\\n", " ")
	for _, r := range []struct{ old, new string }{
		{"/srv/", srv + "/"},
		{"-v olivares-data:", "-v " + s.volume + ":"},
		{"' olivares)", "' " + s.name + ")"},
		{"docker stop olivares", "docker stop " + s.name},
		{"docker start olivares", "docker start " + s.name},
		{`"<your name>"`, `"Larkspur Freight IT"`},
		{`"<why>"`, `"J1 restore on a second machine"`},
	} {
		text = strings.ReplaceAll(text, r.old, r.new)
	}
	var script strings.Builder
	script.WriteString(`asroot() { docker run --rm --user 0 -v "$WORK:$WORK" -w "$WORK" --entrypoint /bin/sh "$HELPER" -c "$1"; }` + "\n")
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "sudo "); ok {
			line = "asroot '" + strings.ReplaceAll(rest, "'", `'\''`) + "'"
		}
		script.WriteString(line + "\n")
	}
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", script.String())
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "WORK="+work, "HELPER="+img.host)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("INSTALL.md's block:\n%s\n%v\n%s", text, err, out)
	}
}

// asRoot runs a shell command as root in a container of the image, the test's directory at its own path.
func asRoot(t *testing.T, img images, work, command string) {
	t.Helper()
	out, err := exec.Command("docker", "run", "--rm", "--user", "0", "-v", work+":"+work, "-w", work,
		"--entrypoint", "/bin/sh", img.host, "-c", command).CombinedOutput()
	if err != nil {
		t.Fatalf("as root: %s: %v\n%s", command, err, out)
	}
}

func hostName(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("hostname", "-f").Output()
	name := strings.TrimSpace(string(out))
	if err != nil || name == "" {
		t.Fatalf("hostname -f: %v %q", err, out)
	}
	return name
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, tail(out, 40))
	}
	return string(out)
}

func command(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

func keys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

func tail(b []byte, lines int) string {
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
