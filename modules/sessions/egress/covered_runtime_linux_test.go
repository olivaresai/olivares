// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A person's own service (install.sh --user) has its runtime directory inside the one of their
// user manager: /run/user/<uid>/olivares, with the manager's bus beside it. The proxy of every
// session keeps its socket there, and the session's helper covers /run/user/<uid>, so that no
// session reaches the bus. The session still reaches its provider, at the provider's own address
// and through HTTP_PROXY, and it sees nothing of the directory: it is empty, the bus and the
// engine's runtime directory are not there, and neither the tool nor what it can read of its
// helper has a descriptor that leads into it. Before, the helper's relays dialed the socket by its
// path after the cover: every request of the tool failed, and the tool tried again without end.
func TestASessionOfAUserServiceReachesItsProviderAndNotItsUserManager(t *testing.T) {
	confine.RequireLandlock(t, 0)
	run, err := os.MkdirTemp("", "run-user-") // short: the socket's path is within the limit, as in /run/user/1000
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	runtime := filepath.Join(run, "olivares")
	if err := os.Mkdir(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	bus, err := net.Listen("unix", filepath.Join(run, "bus"))
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("RUNTIME_DIRECTORY", runtime)

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "the-provider-answered\n")
	}))
	defer provider.Close()

	script := `
ask() { timeout 10 bash -c 'exec 3<>"/dev/tcp/127.0.0.1/$0" && printf "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n" "$1" "$2" >&3 && cat <&3' "$@" 2>/dev/null | grep -o the-provider-answered; }
leads() { n=0; for fd in "$1"/fd/*; do case "$(readlink "$fd" 2>/dev/null)" in "$run"*) n=$((n+1));; esac; done; echo "$n"; }
run=$1 provider=$2
echo "provider=$(ask "${provider##*:}" / "${provider#http://}")"
echo "proxied=$(ask "${HTTP_PROXY##*:}" "$provider/" "${provider#http://}")"
echo "entries=$(ls -A "$run" | wc -l)"
[ -e "$run/bus" ] && echo bus=there || echo bus=hidden
[ -e "$run/olivares" ] && echo runtime=there || echo runtime=hidden
echo "tool=$(leads /proc/$$)"
echo "helper=$(leads /proc/$PPID)"
`
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	// The runtime directory is granted, so that Landlock is not what keeps the tool out of it.
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}, ReadOnly: []string{run}}, "/bin/sh", "-c", script, "sh", run, provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(confine.UserBusDirs(), run) {
		t.Fatalf("%s is not taken for a user manager's directory: the test would prove nothing", run)
	}
	if confine.UserBusExposed(cmd) {
		confine.RequireConfined(t, confine.UserBusUnhideable())
	}
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	ready, release, preview, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !strings.HasPrefix(preview, runtime+"/") {
		t.Fatalf("the proxy's directory is %s, not inside %s: the test would prove nothing", filepath.Dir(preview), runtime)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("the session did not start: %v: %s", err, stderr.String())
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("session: %v: %s%s", err, stdout.String(), stderr.String())
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		name, value, _ := strings.Cut(line, "=")
		got[name] = strings.TrimSpace(value)
	}
	want := map[string]string{"provider": "the-provider-answered", "proxied": "the-provider-answered",
		"entries": "0", "bus": "hidden", "runtime": "hidden", "tool": "0", "helper": "0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the session saw %v, want %v\nits helper said: %s", got, want, stderr.String())
	}
}
