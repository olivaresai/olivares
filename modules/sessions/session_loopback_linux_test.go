// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// ownLoopbackScript is what an agent does with the app it builds: it starts a server and asks
// for it with ordinary tools, all of which obey the session's HTTP_PROXY. Then it asks for the
// engine's two declared endpoints, and for a listener of this host's loopback, directly and
// through the session's proxy. Arguments: provider, control, then this host's listeners.
const ownLoopbackScript = `
python3 -m http.server --bind 127.0.0.1 3000 >/dev/null 2>&1 &
python3 -m http.server --bind ::1 3000 >/dev/null 2>&1 &
i=0
while [ $i -lt 200 ]; do
  curl -sf --noproxy '*' -o /dev/null http://127.0.0.1:3000/ && curl -gsf --noproxy '*' -o /dev/null 'http://[::1]:3000/' && break
  i=$((i+1)); sleep 0.1
done
for url in http://127.0.0.1:3000/ http://localhost:3000/ 'http://[::1]:3000/'; do
  echo "curl $url $(curl -gs --max-time 10 "$url")"
  case $url in *::1*) continue ;; esac # urllib and fetch match an IPv6 host only in brackets, which httpx refuses
  echo "python $url $(python3 -c 'import sys, urllib.request; print(urllib.request.urlopen(sys.argv[1], timeout=10).read().decode())' "$url" 2>&1 | tail -n 1)"
  echo "node $url $(NODE_USE_ENV_PROXY=1 node -e 'fetch(process.argv[1]).then(r => r.text()).then(t => console.log(t), e => console.log(String(e)))' "$url" 2>&1 | tail -n 1)"
done
provider=$1 control=$2
shift 2
echo "provider $(curl -s --max-time 10 "$provider")"
echo "control $(curl -s --max-time 10 -H 'Authorization: Bearer x' "$control")"
echo "control-other-path $(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -H 'Authorization: Bearer x' "$control/other")"
for url in "$@"; do
  curl -gs --max-time 10 "$url"; echo "host-direct exit $?"
  echo "host-proxied $(curl -gs -o /dev/null -w '%{http_code}' --noproxy '' --max-time 10 "$url")"
done
echo done
`

// A session has a loopback of its own (issue 405): a tool that obeys HTTP_PROXY reaches the
// server the session itself runs there, by its address or as localhost, for every kind of
// session network. The host's loopback stays another network: a listener there is reached
// neither directly nor through the proxy, and the engine's declared endpoints keep the checks of
// the session's proxy.
func TestASessionReachesItsOwnLoopbackAndNeverTheHosts(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this reproducer runs the session's real network boundary, which requires Landlock: " + s.Reason)
	}
	for _, tool := range []string{"python3", "curl", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("this reproducer runs %s in the session: %v", tool, err)
		}
	}
	if _, ok := egress.RouteAvailable(); !ok {
		t.Fatal("a session's route to the network needs pasta (package passt) or slirp4netns on the host, as the packages require")
	}
	answer := func(body string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
	}
	provider, control := httptest.NewServer(answer("the provider")), httptest.NewServer(answer("the engine"))
	defer provider.Close()
	defer control.Close()
	var touched atomic.Int32
	var hosts []string
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		l, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewUnstartedServer(answer("this host"))
		_ = s.Listener.Close()
		s.Listener = l
		s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				touched.Add(1)
			}
		}
		s.Start()
		defer s.Close()
		hosts = append(hosts, s.URL+"/")
	}
	toolRoots := toolchainRootsOutsideSystem(t, "python3", "curl", "node")
	defer confine.AddSystemReadOnlyForTest(toolRoots...)()

	open := openNetworkPolicy(provider.URL)
	open.Controls = []string{control.URL + "/permission-prompt"}
	for name, policy := range map[string]*egress.Policy{
		"held to no host": open,
		"bound provider":  {Providers: []string{provider.URL}, Controls: []string{control.URL + "/permission-prompt"}},
	} {
		t.Run(name, func(t *testing.T) {
			touched.Store(0)
			folder := t.TempDir()
			if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("the session's app"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			proc, err := NewProcRunner().Launch(ctx, LaunchSpec{Dir: folder, Program: "/bin/sh", WaitDelay: time.Second,
				Args:        append([]string{"-c", ownLoopbackScript, "sh", provider.URL + "/", control.URL + "/permission-prompt"}, hosts...),
				Env:         []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}, {Name: "HOME", Value: folder}},
				Confinement: &confine.Policy{ReadWrite: []string{folder}, ReadOnly: toolRoots}, ConfinementRequired: true,
				NetworkPolicy: policy})
			if err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			for frame := range proc.Output() {
				output.Write(frame.Data)
				output.WriteByte('\n')
			}
			if _, err := proc.Wait(); err != nil {
				t.Fatalf("the session: %v\n%s", err, output.String())
			}
			var want []string
			for _, url := range []string{"http://127.0.0.1:3000/", "http://localhost:3000/", "http://[::1]:3000/"} {
				for _, client := range []string{"curl", "python", "node"} {
					if client == "curl" || !strings.Contains(url, "::1") {
						want = append(want, client+" "+url+" the session's app")
					}
				}
			}
			want = append(want, "provider the provider", "control the engine", "control-other-path 403")
			for range hosts {
				want = append(want, "host-direct exit 7", "host-proxied 403") // 7: curl's connection refused
			}
			want = append(want, "done")
			var got []string
			for _, line := range strings.Split(output.String(), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					got = append(got, line)
				}
			}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("the session measured\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if n := touched.Load(); n != 0 {
				t.Errorf("%d connections from the session arrived at this host's own loopback", n)
			}
		})
	}
}
