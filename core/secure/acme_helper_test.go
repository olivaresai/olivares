// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package secure

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/platform/config/env"
	"golang.org/x/net/http/httpproxy"

	"github.com/olivaresai/olivares/core/airgap"
)

// The test binary is also the DNS-01 helper (the engine's binary in production) and the session
// child the concurrency test starts.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == DNS01HelperArg {
		os.Exit(RunDNS01Helper())
	}
	if raw := os.Getenv(sessionProbeEnv); raw != "" {
		os.Exit(runSessionProbe(raw))
	}
	os.Exit(m.Run())
}

// dnsCanary is shaped like a provider secret; it must never be found outside the helper's memory.
const dnsCanary = "olvSECRETcanary-7c1d9a4e0b2f-dns01"

// probeProvider is a helper provider for tests only: it reads its secret through lego's
// <NAME>_FILE, as plesk and transip do, reports what it sees at each stage into a directory the
// test names, and in mode "block" waits there until the test lets it go.
func init() {
	acmeHelperCatalog["test-probe"] = acmeHelperDefinition{
		fields: []ACMEField{{Name: "TEST_PROBE_SECRET", Secret: true}, {Name: "TEST_PROBE_DIR"}, {Name: "TEST_PROBE_MODE"}},
		public: map[string]string{"TEST_PROBE_DIR": "TEST_PROBE_DIR", "TEST_PROBE_MODE": "TEST_PROBE_MODE"},
		files:  []acmeHelperFile{fieldFile("TEST_PROBE_SECRET_FILE", "TEST_PROBE_SECRET")},
		start:  startProbeProvider,
	}
}

type probeProvider struct{ secret, dir, mode string }

// probeStage is what the helper reports at a stage: its pid, environment and descriptors.
type probeStage struct {
	PID        int      `json:"pid"`
	Env        []string `json:"env"`
	FDs        []string `json:"fds"`
	SecretRead bool     `json:"secret_read"`
}

func startProbeProvider() (challenge.Provider, error) {
	p := &probeProvider{secret: env.GetOrFile("TEST_PROBE_SECRET"), dir: os.Getenv("TEST_PROBE_DIR"), mode: os.Getenv("TEST_PROBE_MODE")}
	if err := p.stage("configuring"); err != nil {
		return nil, err
	}
	if p.secret == "" {
		return nil, errors.New("probe: no secret")
	}
	if p.mode == "fail-configure" {
		// What a real provider does: the upstream refusal quotes the credential.
		return nil, fmt.Errorf("probe: upstream refused the credential %s", p.secret)
	}
	return p, nil
}

func (p *probeProvider) Present(string, string, string) error {
	if err := p.stage("presenting"); err != nil {
		return err
	}
	// Every stream a library could write to: none of them reaches the engine.
	fmt.Fprintln(os.Stderr, "probe:", p.secret)
	fmt.Fprintln(os.Stdout, "probe:", p.secret)
	log.Print("probe: ", p.secret)
	if p.mode == "fail-present" {
		return fmt.Errorf("probe: upstream refused %s", p.secret)
	}
	return nil
}

func (p *probeProvider) CleanUp(string, string, string) error { return nil }

func (p *probeProvider) Timeout() (time.Duration, time.Duration) {
	return 7 * time.Second, 3 * time.Second
}

func (p *probeProvider) stage(name string) error {
	report := probeStage{PID: os.Getpid(), Env: os.Environ(), FDs: fdLinks("self"), SecretRead: p.secret != ""}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	tmp := filepath.Join(p.dir, name+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(p.dir, name+".json")); err != nil {
		return err
	}
	if p.mode != "block" {
		return nil
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(p.dir, name+".go")); err == nil {
			return nil
		}
	}
	return errors.New("probe: never let go")
}

// fdLinks lists the targets of /proc/<pid>/fd, or one entry naming why it could not be listed.
func fdLinks(pid string) []string {
	dir := "/proc/" + pid + "/fd"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{"error: " + err.Error()}
	}
	var out []string
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			target = "error: " + err.Error()
		}
		out = append(out, e.Name()+" -> "+target)
	}
	return out
}

func probeFields(dir, mode string) map[string]string {
	return map[string]string{"TEST_PROBE_SECRET": dnsCanary, "TEST_PROBE_DIR": dir, "TEST_PROBE_MODE": mode}
}

func readStage(t *testing.T, dir, name string) probeStage {
	t.Helper()
	var raw []byte
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		var err error
		if raw, err = os.ReadFile(filepath.Join(dir, name+".json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the helper never reached %s", name)
		}
	}
	var stage probeStage
	if err := json.Unmarshal(raw, &stage); err != nil {
		t.Fatal(err)
	}
	return stage
}

func closeProvider(t *testing.T, p challenge.Provider) {
	t.Helper()
	if c, ok := p.(io.Closer); ok {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
}

// The helper's environment is the allowlist and nothing else: the provider's non-secret
// settings, fixed values, descriptor paths, CA bundle paths, a proxy without credentials and air-gap
// mode with its addresses. No secret field's value, no PATH, HOME or shell, no proxy with user
// information, nothing else of the engine's own environment.
func TestDNS01HelperEnvironmentIsAnAllowlist(t *testing.T) {
	engine := map[string]string{
		"PATH": "/usr/bin", "HOME": "/var/lib/olivares", "SHELL": "/bin/bash", "LEGO_DEBUG_DNS_API_HTTP_CLIENT": "true",
		"OLIVARES_SECRET_KEY": "engine-" + dnsCanary, "AWS_SECRET_ACCESS_KEY": "engine-" + dnsCanary,
		"SSL_CERT_FILE": "/etc/pki/tls/certs/ca-bundle.crt", "NO_PROXY": "localhost",
		"HTTPS_PROXY": "http://user:" + dnsCanary + "@proxy.example.test:3128", "HTTP_PROXY": "http://proxy.example.test:3128",
		airgap.EnvAirgap: "1", airgap.EnvAirgapAllowCIDRs: "10.1.0.0/16",
	}
	lookup := func(k string) (string, bool) { v, ok := engine[k]; return v, ok }
	for name, def := range acmeHelperCatalog {
		values := map[string]string{}
		for i, f := range def.fields {
			values[f.Name] = fmt.Sprintf("https://value-%d.example.test/%s", i, f.Name)
			if f.Secret {
				values[f.Name] = fmt.Sprintf("%s-%d", dnsCanary, i)
			}
		}
		got := dns01HelperEnv(name, def, values, lookup)
		allowed := map[string]bool{dns01HelperProviderEnv: true, dns01HelperFilesEnv: true, "SSL_CERT_FILE": true, "NO_PROXY": true, "HTTP_PROXY": true,
			airgap.EnvAirgap: true, airgap.EnvAirgapAllowCIDRs: true}
		for k := range def.fixed {
			allowed[k] = true
		}
		for _, k := range def.public {
			allowed[k] = true
		}
		paths := map[string]bool{airgap.EnvAirgap + "=1": true, airgap.EnvAirgapAllowCIDRs + "=10.1.0.0/16": true}
		for i, f := range def.files {
			for _, k := range f.envs {
				allowed[k] = true
				paths[k+"=/proc/self/fd/"+strconv.Itoa(dns01FirstFileFD+i)] = true
			}
		}
		seen := map[string]bool{}
		for _, kv := range got {
			k, v, _ := strings.Cut(kv, "=")
			if !allowed[k] {
				t.Errorf("%s: the helper's environment carries %s", name, k)
			}
			if strings.Contains(v, dnsCanary) {
				t.Errorf("%s: %s carries a credential value", name, k)
			}
			seen[kv] = true
		}
		for kv := range paths {
			if !seen[kv] {
				t.Errorf("%s: %s is missing", name, kv)
			}
		}
		for _, k := range []string{"PATH", "HOME", "SHELL", "HTTPS_PROXY", "LEGO_DEBUG_DNS_API_HTTP_CLIENT"} {
			for _, kv := range got {
				if strings.HasPrefix(kv, k+"=") {
					t.Errorf("%s: the helper's environment carries %s", name, k)
				}
			}
		}
	}
}

// A proxy variable reaches the helper only as scheme://host[:port]. Every form net/http would
// authenticate with is dropped, the scheme-less and opaque ones included: "user:pass@host:port"
// parses as scheme "user" with no user information, and httpproxy then prepends http:// and sends
// the credentials. Each case is checked against httpproxy itself, the parser net/http uses.
func TestDNS01HelperDropsEveryProxyWithCredentials(t *testing.T) {
	cases := []struct {
		value string
		kept  bool
	}{
		{"user:" + dnsCanary + "@proxy.corp:3128", false},
		{"http:user:" + dnsCanary + "@proxy.corp:3128", false},
		{"http://user:" + dnsCanary + "@proxy.corp:3128", false},
		{"https://user@proxy.corp:3128", false},
		{"https://" + dnsCanary + "@proxy.corp:3128", false},
		{"socks5://user:" + dnsCanary + "@proxy.corp:1080", false},
		{"http://proxy.corp:3128/?token=" + dnsCanary, false},
		{"http://proxy.corp:3128/" + dnsCanary, false},
		{"ftp://proxy.corp:3128", false},
		{"http://proxy.corp:3128", true},
		{"https://proxy.corp:3128", true},
		{"proxy.corp:3128", true},
		{"http://proxy.corp:3128/", true},
		{"socks5h://proxy.corp:1080", true},
		{"http://[2001:db8::1]:3128", true},
	}
	def := acmeHelperCatalog["test-probe"]
	target, _ := url.Parse("https://dns.example.test/")
	for _, c := range cases {
		proxied, err := (&httpproxy.Config{HTTPSProxy: c.value}).ProxyFunc()(target)
		if c.kept && (err != nil || proxied == nil || proxied.User != nil) {
			t.Errorf("%q: net/http reads %v, %v", c.value, proxied, err)
		}
		if strings.Contains(c.value, "@") && (err != nil || proxied == nil || proxied.User == nil) {
			t.Errorf("%q is not a form net/http authenticates with: %v, %v", c.value, proxied, err)
		}
		for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
			env := dns01HelperEnv("test-probe", def, nil, func(k string) (string, bool) {
				if k == key {
					return c.value, true
				}
				return "", false
			})
			if got := slices.Contains(env, key+"="+c.value); got != c.kept {
				t.Errorf("%s=%q: kept=%v, want %v", key, c.value, got, c.kept)
			}
			for _, kv := range env {
				if strings.Contains(kv, dnsCanary) || (!c.kept && strings.HasPrefix(kv, key+"=")) {
					t.Errorf("%s=%q reached the helper as %q", key, c.value, kv)
				}
			}
		}
	}
}

// A failed exchange ends the helper at once: a presentation that timed out never leaves its late
// reply to answer the cleanup, and the cleanup does not wait out another timeout.
func TestDNS01HelperEndsAfterAFailedExchange(t *testing.T) {
	dir := t.TempDir()
	built := make(chan challenge.Provider, 1)
	go func() {
		p, err := BuildACMEDNSProvider("test-probe", probeFields(dir, "block"))
		if err != nil {
			t.Error(err)
		}
		built <- p
	}()
	readStage(t, dir, "configuring")
	if err := os.WriteFile(filepath.Join(dir, "configuring.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	provider := <-built
	if provider == nil {
		t.Fatal("no provider")
	}
	defer closeProvider(t, provider)
	short := dns01OpTimeout
	dns01OpTimeout = 300 * time.Millisecond
	defer func() { dns01OpTimeout = short }()
	if err := provider.Present("x.example.test", "token", "key"); err == nil || err.Error() != errDNS01Helper.Error() {
		t.Fatalf("a presentation past its deadline reads %v", err)
	}
	started := time.Now()
	if err := provider.CleanUp("x.example.test", "token", "key"); err == nil || err.Error() != errDNS01Helper.Error() {
		t.Fatalf("the cleanup after a timed-out presentation reads %v", err)
	}
	if waited := time.Since(started); waited > 100*time.Millisecond {
		t.Fatalf("the cleanup waited %v on a helper that was already ended", waited)
	}
}

// Every helper field is classified, and the classification is this table: a change to it is a
// reviewed change. A non-secret field is configuration a person may read; uncertainty is secret.
// Each secret reaches the helper inside a memory file and only there.
func TestDNS01HelperFieldsAreClassified(t *testing.T) {
	want := map[string]map[string]bool{
		"designate": {
			"OS_AUTH_URL": false, "OS_REGION_NAME": false, "OS_PROJECT_ID": false, "DESIGNATE_ZONE_NAME": false,
			"OS_PROJECT_NAME": true, "OS_USER_DOMAIN_NAME": true, "OS_PROJECT_DOMAIN_NAME": true, "OS_USERNAME": true,
			"OS_USER_ID": true, "OS_PASSWORD": true, "OS_APPLICATION_CREDENTIAL_ID": true, "OS_APPLICATION_CREDENTIAL_NAME": true,
			"OS_APPLICATION_CREDENTIAL_SECRET": true,
		},
		"plesk":     {"PLESK_SERVER_BASE_URL": false, "PLESK_USERNAME": true, "PLESK_PASSWORD": true},
		"transip":   {"TRANSIP_ACCOUNT_NAME": true, "TRANSIP_PRIVATE_KEY_PATH": true},
		"hyperone":  {"HYPERONE_PASSPORT_LOCATION": true, "HYPERONE_LOCATION_ID": false, "HYPERONE_API_URL": false},
		"lightsail": {"AWS_ACCESS_KEY_ID": true, "AWS_SECRET_ACCESS_KEY": true, "AWS_SESSION_TOKEN": true, "LIGHTSAIL_REGION": false, "DNS_ZONE": false},
	}
	for name, def := range acmeHelperCatalog {
		if strings.HasPrefix(name, "test-") {
			continue
		}
		classes, ok := want[name]
		if !ok {
			t.Errorf("%s: no reviewed classification", name)
			continue
		}
		if len(classes) != len(def.fields) {
			t.Errorf("%s: %d fields, %d classified", name, len(def.fields), len(classes))
		}
		values := map[string]string{}
		for _, f := range def.fields {
			if secret, ok := classes[f.Name]; !ok || secret != f.Secret {
				t.Errorf("%s: %s is secret=%v, the reviewed table says %v", name, f.Name, f.Secret, secret)
			}
			values[f.Name] = "AKIA" + strings.ReplaceAll(f.Name, "_", "") + "x"
		}
		for field := range def.public {
			if classes[field] {
				t.Errorf("%s: secret field %s would be in the environment", name, field)
			}
		}
		var files []byte
		for _, f := range def.files {
			data, err := f.compose(values)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			files = append(files, data...)
		}
		for field, secret := range classes {
			if secret && !bytes.Contains(files, []byte(values[field])) {
				t.Errorf("%s: secret field %s never reaches the helper's memory files", name, field)
			}
		}
	}
	if _, clash := acmeCatalog["designate"]; clash {
		t.Fatal("designate is built in the engine's process")
	}
}

// Designate's file authentication and region are the lines of the pinned module the helper
// relies on (acme_helper.go).
func TestDesignateCitationsAreLinesOfThePinnedModule(t *testing.T) {
	dir := legoModuleDir(t)
	for ref, marker := range map[string]string{
		"providers/dns/designate/designate.go:86":  "clientconfig.AuthOptions(&clientconfig.ClientOpts{",
		"providers/dns/designate/designate.go:118": `Region: os.Getenv("OS_REGION_NAME"),`,
	} {
		path, n, _ := strings.Cut(ref, ":")
		line, _ := strconv.Atoi(n)
		if got := sourceLine(t, dir, path, line); !strings.Contains(got, marker) {
			t.Errorf("%s is %q, not the cited %q", ref, strings.TrimSpace(got), marker)
		}
	}
}

// Every DNS provider of the pinned module is either offered (built in the engine or in the
// helper) or listed as unavailable with its reason: none is left out silently, none is invented.
func TestEveryLegoProviderIsOfferedOrExplained(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(legoModuleDir(t), "providers/dns/zz_gen_dns_providers.go"))
	if err != nil {
		t.Fatal(err)
	}
	offered := map[string]bool{}
	for _, name := range ACMEProviders() {
		if !strings.HasPrefix(name, "test-") {
			offered[name] = true
		}
	}
	unavailable := map[string]bool{}
	for _, p := range ACMEUnavailableProviders() {
		if offered[p.Name] {
			t.Errorf("%s is both offered and unavailable", p.Name)
		}
		unavailable[p.Name] = true
	}
	known := map[string]bool{}
	cases := regexp.MustCompile(`(?m)^\s*case ((?:"[a-z0-9.-]+",?\s*)+):`).FindAllStringSubmatch(string(raw), -1)
	if len(cases) < 190 {
		t.Fatalf("read %d providers from the pinned registry", len(cases))
	}
	for _, c := range cases {
		names := regexp.MustCompile(`"([a-z0-9.-]+)"`).FindAllStringSubmatch(c[1], -1)
		found := false
		for _, n := range names {
			known[n[1]] = true
			found = found || offered[n[1]] || unavailable[n[1]]
		}
		if !found {
			t.Errorf("lego provider %s is neither offered nor explained", names[0][1])
		}
	}
	for name := range offered {
		if !known[name] {
			t.Errorf("%s is offered but not a provider of %s", name, LegoModule)
		}
	}
	for name := range unavailable {
		if !known[name] {
			t.Errorf("%s is listed unavailable but not a provider of %s", name, LegoModule)
		}
	}
	for _, name := range []string{"designate", "plesk", "transip", "hyperone", "lightsail"} {
		if !offered[name] {
			t.Errorf("%s is not offered", name)
		}
	}
	if len(unavailable) != 6 {
		t.Errorf("%d unavailable providers, the ruling names six", len(unavailable))
	}
	s := ACMESettings{Provider: "cloudxns", Email: "it@example.test"}
	if problem := s.Problem(); !strings.Contains(problem, "not available") || !strings.Contains(problem, "shut down") {
		t.Errorf("an unavailable provider is refused with %q", problem)
	}
}

// The helper refuses to run with anything but the descriptors the engine hands it.
func TestDNS01HelperRefusesWithoutItsDescriptors(t *testing.T) {
	cmd := exec.Command(os.Args[0], DNS01HelperArg)
	cmd.Env = []string{dns01HelperProviderEnv + "=test-probe", dns01HelperFilesEnv + "=1"}
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 64 {
		t.Fatalf("the helper without its socket and placeholder: %v", err)
	}
}

// A provider that fails, quoting its credential upstream, is reported with the fixed sentences:
// at configuration and at presentation the engine's error holds no credential.
func TestDNS01HelperAnswersFixedCodesOnly(t *testing.T) {
	dir := t.TempDir()
	if p, err := BuildACMEDNSProvider("test-probe", probeFields(dir, "fail-configure")); err == nil || p != nil {
		t.Fatal("a provider the helper could not build was handed over")
	} else if err.Error() != errDNS01Configure.Error() {
		t.Fatalf("configuration failure reads %q", err)
	}
	if !readStage(t, dir, "configuring").SecretRead {
		t.Fatal("the helper did not read the secret from its memory file")
	}
	dir = t.TempDir()
	p, err := BuildACMEDNSProvider("test-probe", probeFields(dir, "fail-present"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeProvider(t, p)
	if err := p.Present("x.example.test", "token", "key"); err == nil || err.Error() != errDNS01Present.Error() {
		t.Fatalf("presentation failure reads %v", err)
	}
	if timeout, interval := p.(challenge.ProviderTimeout).Timeout(); timeout != 7*time.Second || interval != 3*time.Second {
		t.Fatalf("the provider's timeout came back as %v/%v", timeout, interval)
	}
	if err := p.CleanUp("x.example.test", "token", "key"); err != nil {
		t.Fatal(err)
	}
	closeProvider(t, p)
	if err := p.Present("x.example.test", "token", "key"); err == nil {
		t.Fatal("a closed helper still presents")
	}
}

// What the helper writes to its standard streams and its loggers never reaches the engine's
// console: they are /dev/null.
func TestDNS01HelperOutputNeverReachesTheConsole(t *testing.T) {
	const child = "OLIVARES_TEST_DNS01_CONSOLE"
	if dir := os.Getenv(child); dir != "" {
		p, err := BuildACMEDNSProvider("test-probe", probeFields(dir, "fail-present"))
		if err != nil {
			t.Fatal(err)
		}
		_ = p.Present("x.example.test", "token", "key")
		closeProvider(t, p)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDNS01HelperOutputNeverReachesTheConsole$", "-test.v")
	cmd.Env = append(os.Environ(), child+"="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("PASS")) {
		t.Fatalf("the console fixture did not complete: %v", err)
	}
	if bytes.Contains(out, []byte(dnsCanary)) {
		t.Fatal("the helper's output reached the engine's console")
	}
}

// sessionProbeEnv makes the test binary a session child that looks for a credential everywhere a
// process of the engine's user can: its own descriptors and environment, and every descriptor,
// environment and command line of the engine and the engine's other children.
const sessionProbeEnv = "OLIVARES_TEST_DNS01_SESSION_PROBE"

type sessionProbeReport struct {
	OwnFDs    []string             `json:"own_fds"`
	OwnEnv    []string             `json:"own_env"`
	Processes []sessionProbeTarget `json:"processes"`
}

type sessionProbeTarget struct {
	PID      int      `json:"pid"`
	Helper   bool     `json:"helper"`
	Cmdline  string   `json:"cmdline"`
	Environ  string   `json:"environ"`
	FDs      []string `json:"fds"`
	Contents []string `json:"contents"`
}

func runSessionProbe(raw string) int {
	engine, err := strconv.Atoi(raw)
	if err != nil {
		return 2
	}
	report := sessionProbeReport{OwnFDs: fdLinks("self"), OwnEnv: os.Environ()}
	pids := []int{engine}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) > 1 && fields[1] == raw {
			pids = append(pids, pid)
		}
	}
	for _, pid := range pids {
		p := strconv.Itoa(pid)
		target := sessionProbeTarget{PID: pid, FDs: fdLinks(p)}
		if cmdline, err := os.ReadFile("/proc/" + p + "/cmdline"); err == nil {
			target.Cmdline = string(bytes.ReplaceAll(cmdline, []byte{0}, []byte{' '}))
			target.Helper = strings.Contains(target.Cmdline, DNS01HelperArg)
		}
		if environ, err := os.ReadFile("/proc/" + p + "/environ"); err == nil {
			target.Environ = string(environ)
		} else {
			target.Environ = "error: " + err.Error()
		}
		for _, link := range target.FDs {
			fd, dest, _ := strings.Cut(link, " -> ")
			// Regular files only (a memory file is one): sockets, pipes and terminals are not
			// files procfs reopens, and reading a terminal would wait.
			if info, err := os.Stat("/proc/" + p + "/fd/" + fd); err != nil || !info.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile("/proc/" + p + "/fd/" + fd)
			if err != nil {
				target.Contents = append(target.Contents, dest+": error: "+err.Error())
			} else if strings.HasPrefix(dest, "/memfd:") {
				target.Contents = append(target.Contents, dest+": "+string(data))
			}
		}
		report.Processes = append(report.Processes, target)
	}
	raw2, err := json.Marshal(report)
	if err != nil {
		return 2
	}
	_, _ = os.Stdout.Write(raw2)
	return 0
}

// startSessionChild starts a child of the engine as a session's launcher does (os/exec with the
// engine's environment) and returns what it saw.
func startSessionChild(t *testing.T) (sessionProbeReport, []byte) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), sessionProbeEnv+"="+strconv.Itoa(os.Getpid()))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("session child: %v", err)
	}
	var report sessionProbeReport
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("session child report: %v", err)
	}
	return report, out
}

// checkSessionChild fails when the child saw the credential anywhere, inherited a memory file or
// a socket the engine did not itself inherit (inherited), or found any of the helper's
// environment in the engine's. held: the helper is known to be running and past its start, so
// its /proc entries must refuse the child.
func checkSessionChild(t *testing.T, when string, report sessionProbeReport, raw []byte, inherited map[string]bool, held bool) {
	t.Helper()
	if bytes.Contains(raw, []byte(dnsCanary)) {
		t.Errorf("%s: a session child read the credential", when)
	}
	for _, link := range report.OwnFDs {
		_, dest, _ := strings.Cut(link, " -> ")
		if (strings.HasPrefix(dest, "/memfd:") || strings.HasPrefix(dest, "socket:")) && !inherited[dest] {
			t.Errorf("%s: a session child inherited %s", when, link)
		}
	}
	for _, kv := range report.OwnEnv {
		if strings.HasPrefix(kv, "OLIVARES_ACME_DNS01_") || strings.HasPrefix(kv, "TEST_PROBE_SECRET_FILE=") || strings.Contains(kv, "/proc/self/fd/") {
			t.Errorf("%s: the engine's environment, inherited by a session child, carries %s", when, kv)
		}
	}
	helpers := 0
	for _, p := range report.Processes {
		for _, c := range p.Contents {
			if strings.HasPrefix(c, "/memfd:"+dns01MemfdName) && !strings.Contains(c, ": error: ") {
				t.Errorf("%s: a session child opened %s of process %d", when, c, p.PID)
			}
		}
		if !p.Helper || !held {
			continue
		}
		helpers++
		// Not dumpable: its descriptors and environment are not the session's to list or read.
		if len(p.FDs) != 1 || !strings.Contains(p.FDs[0], "permission denied") {
			t.Errorf("%s: a session child listed the helper's descriptors: %v", when, p.FDs)
		}
		if !strings.Contains(p.Environ, "permission denied") {
			t.Errorf("%s: a session child read the helper's environment", when)
		}
	}
	if held && helpers == 0 {
		t.Errorf("%s: the session child did not find the running helper", when)
	}
}

// A session child started while the helper holds the credential, at its configuration and during
// a presentation, sees neither the credential nor its anonymous descriptor: not among its own
// descriptors or environment, not through the helper's or the engine's /proc entries. Children
// started throughout the helper's life see nothing either.
func TestConcurrentSessionChildSeesNeitherTheCredentialNorItsDescriptor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every process's descriptors: the engine and its sessions never run as root")
	}
	before := slices.Sorted(slices.Values(os.Environ()))
	// What the engine itself inherited from its parent (a test runner's socket) its children
	// inherit too; anything beyond it would come from the helper's start.
	inherited := map[string]bool{}
	for _, link := range fdLinks("self") {
		_, dest, _ := strings.Cut(link, " -> ")
		inherited[dest] = true
	}
	stop := make(chan struct{})
	var storm sync.WaitGroup
	var stormMu sync.Mutex
	var stormReports [][]byte
	storm.Add(1)
	go func() {
		defer storm.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), sessionProbeEnv+"="+strconv.Itoa(os.Getpid()))
			if out, err := cmd.Output(); err == nil {
				stormMu.Lock()
				stormReports = append(stormReports, out)
				stormMu.Unlock()
			}
		}
	}()

	dir := t.TempDir()
	built := make(chan error, 1)
	var p challenge.Provider
	go func() {
		var err error
		p, err = BuildACMEDNSProvider("test-probe", probeFields(dir, "block"))
		built <- err
	}()
	configuring := readStage(t, dir, "configuring")
	if !configuring.SecretRead {
		t.Fatal("the helper did not read the secret")
	}
	memfd := false
	for _, link := range configuring.FDs {
		memfd = memfd || strings.HasPrefix(link, strconv.Itoa(dns01FirstFileFD)+" -> /memfd:"+dns01MemfdName)
	}
	if !memfd {
		t.Fatalf("the helper did not read its secret from an anonymous memory file: %v", configuring.FDs)
	}
	for _, kv := range configuring.Env {
		if strings.Contains(kv, dnsCanary) {
			t.Fatal("the helper's own environment carries the credential")
		}
	}
	if !slices.Contains(configuring.Env, "TEST_PROBE_SECRET_FILE=/proc/self/fd/4") {
		t.Fatalf("the helper's environment does not name its descriptor: %v", configuring.Env)
	}
	report, raw := startSessionChild(t)
	checkSessionChild(t, "configuring", report, raw, inherited, true)
	if err := os.WriteFile(filepath.Join(dir, "configuring.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-built; err != nil {
		t.Fatal(err)
	}
	presented := make(chan error, 1)
	go func() { presented <- p.Present("x.example.test", "token", "key") }()
	presenting := readStage(t, dir, "presenting")
	for _, link := range presenting.FDs {
		if strings.Contains(link, "/memfd:") {
			t.Errorf("the helper still holds a memory file after configuration: %s", link)
		}
	}
	report, raw = startSessionChild(t)
	checkSessionChild(t, "presenting", report, raw, inherited, true)
	if err := os.WriteFile(filepath.Join(dir, "presenting.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-presented; err != nil {
		t.Fatal(err)
	}
	closeProvider(t, p)
	close(stop)
	storm.Wait()
	if len(stormReports) == 0 {
		t.Fatal("no session child ran during the helper's life")
	}
	for i, out := range stormReports {
		var r sessionProbeReport
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatal(err)
		}
		checkSessionChild(t, fmt.Sprintf("session child %d", i), r, out, inherited, false)
	}
	if after := slices.Sorted(slices.Values(os.Environ())); !slices.Equal(before, after) {
		t.Fatal("the engine's environment changed")
	}
}

// fakeOpenStack is a Keystone and a Designate: a token for a password, a DNS endpoint in its
// catalog, and recordsets published into the fake resolver the test authority asks. echo makes
// Keystone refuse and quote the request, credentials included, as an upstream may.
type fakeOpenStack struct {
	dns  *fakeDNS
	srv  *httptest.Server
	echo bool

	mu        sync.Mutex
	passwords []string
	sets      map[string]map[string]any
}

func startFakeOpenStack(t *testing.T, dns *fakeDNS, echo bool) *fakeOpenStack {
	t.Helper()
	f := &fakeOpenStack{dns: dns, echo: echo, sets: map[string]map[string]any{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	// The helper trusts this server through SSL_CERT_FILE, the one CA variable it is given.
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", bundle)
	return f
}

func (f *fakeOpenStack) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost && r.URL.Path == "/v3/auth/tokens" {
		var req struct {
			Auth struct {
				Identity struct {
					Password struct {
						User struct {
							Password string `json:"password"`
						} `json:"user"`
					} `json:"password"`
				} `json:"identity"`
			} `json:"auth"`
		}
		_ = json.Unmarshal(body, &req)
		f.mu.Lock()
		f.passwords = append(f.passwords, req.Auth.Identity.Password.User.Password)
		f.mu.Unlock()
		if f.echo {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("X-Subject-Token", "fake-token")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": map[string]any{
			"expires_at": "2099-01-01T00:00:00.000000Z", "methods": []string{"password"},
			"catalog": []any{map[string]any{"type": "dns", "name": "designate", "id": "dns", "endpoints": []any{
				map[string]any{"id": "e1", "interface": "public", "region": "RegionOne", "region_id": "RegionOne", "url": f.srv.URL + "/dns/"},
			}}},
		}})
		return
	}
	if r.Header.Get("X-Auth-Token") != "fake-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/dns/v2/zones":
		_ = json.NewEncoder(w).Encode(map[string]any{"zones": []any{map[string]any{"id": "zone1", "name": "example.test."}}, "links": map[string]any{}})
	case r.Method == http.MethodGet && r.URL.Path == "/dns/v2/zones/zone1/recordsets":
		list := []any{}
		for _, set := range f.sets {
			if set["name"] == r.URL.Query().Get("name") {
				list = append(list, set)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"recordsets": list, "links": map[string]any{}})
	case r.Method == http.MethodPost && r.URL.Path == "/dns/v2/zones/zone1/recordsets":
		var set map[string]any
		_ = json.Unmarshal(body, &set)
		id := fmt.Sprintf("rs%d", len(f.sets)+1)
		set["id"], set["zone_id"] = id, "zone1"
		f.sets[id] = set
		name, _ := set["name"].(string)
		f.dns.mu.Lock()
		for _, v := range set["records"].([]any) {
			f.dns.records[strings.ToLower(name)] = append(f.dns.records[strings.ToLower(name)], v.(string))
		}
		f.dns.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(set)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/dns/v2/zones/zone1/recordsets/"):
		id := strings.TrimPrefix(r.URL.Path, "/dns/v2/zones/zone1/recordsets/")
		if set, ok := f.sets[id]; ok {
			name, _ := set["name"].(string)
			f.dns.mu.Lock()
			delete(f.dns.records, strings.ToLower(name))
			f.dns.mu.Unlock()
			delete(f.sets, id)
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func designateFields(f *fakeOpenStack, password string) map[string]string {
	return map[string]string{
		"OS_AUTH_URL": f.srv.URL + "/v3", "OS_REGION_NAME": "RegionOne", "OS_PROJECT_ID": "a1b2c3",
		"OS_USERNAME": "acme", "OS_USER_DOMAIN_NAME": "Default", "OS_PASSWORD": password, "DESIGNATE_ZONE_NAME": "example.test.",
	}
}

// OpenStack Designate obtains and renews a certificate through the DNS-01 helper: its file-based
// authentication reads the clouds file from the helper's anonymous descriptor and its region
// from the environment (designate.go:86 and :118); the engine's environment never changes.
func TestDesignateIssuesThroughTheHelperFromAnAnonymousDescriptor(t *testing.T) {
	resolver := startFakeDNS(t)
	openstack := startFakeOpenStack(t, resolver, false)
	directory, client, roots := startPebble(t, resolver.addr)
	before := slices.Sorted(slices.Values(os.Environ()))
	password := "pw-" + dnsCanary
	provider, err := BuildACMEDNSProvider("designate", designateFields(openstack, password))
	if err != nil {
		t.Fatal(err)
	}
	defer closeProvider(t, provider)
	data := t.TempDir()
	acme := ACME{Directory: directory, Email: "it@example.test", AccountKeyPath: filepath.Join(data, "account.key"),
		DNS: provider, HTTPClient: client, Roots: roots, SkipPropagationCheck: true}
	certPath, keyPath := filepath.Join(data, "tls.crt"), filepath.Join(data, "tls.key")
	const host = "designate.example.test"
	if err := acme.IssueInto(t.Context(), certPath, keyPath, host, time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := readLeaf(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: intermediatesOf(t, certPath)}); err != nil {
		t.Fatal(err)
	}
	if renewed, err := acme.RenewInto(t.Context(), certPath, keyPath, host, first.NotAfter.Add(-24*time.Hour)); err != nil || !renewed {
		t.Fatalf("renewal=%v, error=%v", renewed, err)
	}
	openstack.mu.Lock()
	passwords, left := slices.Clone(openstack.passwords), len(openstack.sets)
	openstack.mu.Unlock()
	if len(passwords) == 0 || passwords[0] != password {
		t.Fatal("Keystone did not receive the password from the clouds file")
	}
	if left != 0 {
		t.Fatalf("%d challenge recordsets were left in Designate", left)
	}
	if after := slices.Sorted(slices.Values(os.Environ())); !slices.Equal(before, after) {
		t.Fatal("the engine's environment changed")
	}
}

// An upstream that quotes the credential in its refusal reaches the engine as the fixed
// configuration sentence only.
func TestDesignateRefusalQuotingTheCredentialStaysInTheHelper(t *testing.T) {
	openstack := startFakeOpenStack(t, startFakeDNS(t), true)
	provider, err := BuildACMEDNSProvider("designate", designateFields(openstack, "pw-"+dnsCanary))
	if provider != nil || err == nil {
		t.Fatal("a refused Designate configuration was handed over")
	}
	if err.Error() != errDNS01Configure.Error() || strings.Contains(err.Error(), dnsCanary) {
		t.Fatalf("the refusal reads %q", err)
	}
	openstack.mu.Lock()
	defer openstack.mu.Unlock()
	if len(openstack.passwords) == 0 {
		t.Fatal("the helper never asked Keystone")
	}
}

// The helper is a process of its own, without the engine's guard: in air-gap mode it holds the
// fence itself. A provider outside is not asked, not even through a proxy the fence allows, and one
// on this server is.
func TestAirgapHoldsForTheDNS01Helper(t *testing.T) {
	openstack := startFakeOpenStack(t, startFakeDNS(t), false)
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv(airgap.EnvAirgap, "1")

	outside := designateFields(openstack, "pw-"+dnsCanary)
	outside["OS_AUTH_URL"] = "https://192.0.2.10/v3"
	if provider, err := BuildACMEDNSProvider("designate", outside); err == nil || provider != nil {
		t.Error("a provider outside was configured")
	}
	if n := proxied.Load(); n != 0 {
		t.Errorf("%d requests of the helper left through the proxy", n)
	}
	provider, err := BuildACMEDNSProvider("designate", designateFields(openstack, "pw-"+dnsCanary))
	if err != nil {
		t.Fatalf("a provider on this server: %v", err)
	}
	closeProvider(t, provider)
}
