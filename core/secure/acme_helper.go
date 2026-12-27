// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/providers/dns/designate"
	"github.com/go-acme/lego/v4/providers/dns/hyperone"
	"github.com/go-acme/lego/v4/providers/dns/lightsail"
	"github.com/go-acme/lego/v4/providers/dns/plesk"
	"github.com/go-acme/lego/v4/providers/dns/transip"

	"github.com/olivaresai/olivares/core/airgap"
)

// Some DNS providers of the pinned lego module read their credentials only from the process
// environment or a default credential chain: their typed configuration has no field for them
// (Designate keeps its authentication options unexported and reads OS_REGION_NAME itself,
// providers/dns/designate/designate.go:86 and :118). No credential value may enter any process
// environment, so the engine never builds them in its own process and never changes its own
// environment. It re-executes its own binary as a DNS-01-only helper (DNS01HelperArg) whose
// environment it writes whole from an allowlist:
//
//   - the provider's non-secret settings (a region, an endpoint, a zone) and fixed values;
//   - for each credential file, the path /proc/self/fd/<N> of an anonymous memory file, which
//     the provider's own file-based authentication reads (lego's <NAME>_FILE, OpenStack's
//     clouds file, the AWS shared credentials file);
//   - the system's CA bundle paths, a proxy without credentials in its URL, and air-gap mode with
//     its list of addresses, so the fence holds in the helper too.
//
// Never a credential, a shell, PATH, HOME or a named credential file. The credentials travel
// on one end of a Unix socket pair handed only to the helper (ExtraFiles, close-on-exec in the
// engine: no other child inherits it, and procfs cannot open a socket). The helper first makes
// itself non-dumpable, so a process of the same user cannot open its /proc entries, then writes
// each credential into a sealed memory file of its own at the descriptor number the engine
// reserved for it with /dev/null, builds the provider, and drops every memory file it holds.
// The engine never holds a descriptor with a credential in it: the content exists only in the
// helper. The helper answers presentation and cleanup with fixed codes only, which the engine
// maps to the same closed set of diagnostics as every other provider.

// DNS01HelperArg is the first argument that makes the engine's binary the DNS-01 helper. main
// (and a test binary's TestMain) hands it to RunDNS01Helper before anything else runs.
const DNS01HelperArg = "--acme-dns01-helper-v1"

const (
	// dns01HelperProviderEnv names the helper provider; dns01HelperFilesEnv how many memory
	// files it fills. Both are non-secret.
	dns01HelperProviderEnv = "OLIVARES_ACME_DNS01_PROVIDER"
	dns01HelperFilesEnv    = "OLIVARES_ACME_DNS01_FILES"
	// dns01ControlFD is the helper's end of the socket pair (ExtraFiles[0]); the memory files
	// follow it from dns01FirstFileFD.
	dns01ControlFD   = 3
	dns01FirstFileFD = 4
	// dns01MemfdName is the name the helper gives its memory files (/memfd:<name> in procfs).
	dns01MemfdName = "olivares-acme-dns01"
	// dns01MaxMessage bounds one line of the helper protocol.
	dns01MaxMessage = 1 << 20
	// acmeDesignateCloud is the clouds file's only entry (OS_CLOUD).
	acmeDesignateCloud = "olivares-acme"
)

// dns01OpTimeout bounds one exchange with the helper: start and configuration, one presentation
// or one cleanup. A variable only so a test can shorten it.
var dns01OpTimeout = 2 * time.Minute

// dns01HelperExecutable is the engine's own binary. /proc/self/exe stays the running program even
// when an upgrade replaced the file on disk.
var dns01HelperExecutable = "/proc/self/exe"

// dns01HelperPassThrough are the engine's own variables the helper may see: certificate bundle
// paths (never a credential), proxies whose URL holds no credentials (dns01HelperEnv drops a
// proxy URL with user information), and air-gap mode with the addresses it allows. Nothing else of
// the engine's environment reaches it.
var dns01HelperPassThrough = []string{
	"SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy",
	airgap.EnvAirgap, airgap.EnvAirgapAllowCIDRs,
}

// acmeHelperFile is one anonymous memory file the helper fills: the variables that name its
// path and how its content is made from the fields.
type acmeHelperFile struct {
	envs    []string
	compose func(map[string]string) ([]byte, error)
}

// acmeHelperDefinition is a provider built only inside the DNS-01 helper. Every field is
// classified: a secret field reaches the helper only inside a memory file; a field is non-secret
// only when it is configuration a person may read (a region, an endpoint, a zone, a public
// project identifier). Uncertainty is a secret. public maps non-secret fields to the variable
// that carries them; fixed holds constants.
type acmeHelperDefinition struct {
	fields       []ACMEField
	alternatives [][]string
	public       map[string]string
	fixed        map[string]string
	files        []acmeHelperFile
	check        func(map[string]string) error
	// start runs in the helper: it reads only the environment and the files it names.
	start func() (challenge.Provider, error)
}

// fieldFile is a file holding one field's value exactly (lego's <NAME>_FILE).
func fieldFile(env, field string) acmeHelperFile {
	return acmeHelperFile{envs: []string{env}, compose: func(v map[string]string) ([]byte, error) {
		value := v[field]
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return nil, errors.New("invalid DNS provider field")
		}
		return []byte(value), nil
	}}
}

// contentFile is a file whose content is a file field's contents (acmeFileContents).
func contentFile(env, field string) acmeHelperFile {
	return acmeHelperFile{envs: []string{env}, compose: func(v map[string]string) ([]byte, error) {
		return acmeFileContents(v[field])
	}}
}

func httpsFields(names ...string) func(map[string]string) error {
	return func(v map[string]string) error {
		for _, name := range names {
			if v[name] == "" {
				continue
			}
			if _, err := acmeHTTPSEndpoint(v[name]); err != nil {
				return err
			}
		}
		return nil
	}
}

var acmeHelperCatalog = map[string]acmeHelperDefinition{
	// OpenStack Designate: its file-based authentication (clientconfig with OS_CLOUD,
	// providers/dns/designate/designate.go:86) reads the clouds file OS_CLIENT_CONFIG_FILE names,
	// and its endpoint lookup reads the region from OS_REGION_NAME (designate.go:118).
	"designate": {
		fields: []ACMEField{
			{Name: "OS_AUTH_URL"},
			{Name: "OS_REGION_NAME"},
			{Name: "OS_PROJECT_ID", Optional: true},
			{Name: "OS_PROJECT_NAME", Secret: true, Optional: true},
			{Name: "OS_USER_DOMAIN_NAME", Secret: true, Optional: true},
			{Name: "OS_PROJECT_DOMAIN_NAME", Secret: true, Optional: true},
			{Name: "OS_USERNAME", Secret: true, Optional: true},
			{Name: "OS_USER_ID", Secret: true, Optional: true},
			{Name: "OS_PASSWORD", Secret: true, Optional: true},
			{Name: "OS_APPLICATION_CREDENTIAL_ID", Secret: true, Optional: true},
			{Name: "OS_APPLICATION_CREDENTIAL_NAME", Secret: true, Optional: true},
			{Name: "OS_APPLICATION_CREDENTIAL_SECRET", Secret: true, Optional: true},
			{Name: designate.EnvZoneName, Optional: true},
		},
		alternatives: [][]string{
			{"OS_USERNAME", "OS_PASSWORD"},
			{"OS_USER_ID", "OS_PASSWORD"},
			{"OS_APPLICATION_CREDENTIAL_ID", "OS_APPLICATION_CREDENTIAL_SECRET"},
			{"OS_APPLICATION_CREDENTIAL_NAME", "OS_USERNAME", "OS_APPLICATION_CREDENTIAL_SECRET"},
		},
		public: map[string]string{designate.EnvRegionName: designate.EnvRegionName, designate.EnvZoneName: designate.EnvZoneName},
		fixed:  map[string]string{designate.EnvCloud: acmeDesignateCloud},
		files:  []acmeHelperFile{{envs: []string{"OS_CLIENT_CONFIG_FILE"}, compose: designateCloudsFile}},
		check:  httpsFields("OS_AUTH_URL"),
		start:  func() (challenge.Provider, error) { return designate.NewDNSProvider() },
	},
	// Plesk keeps its server address unexported and reads it with the credentials from the
	// environment (lego's GetOrFile, so <NAME>_FILE).
	"plesk": {
		fields: []ACMEField{
			{Name: plesk.EnvServerBaseURL},
			{Name: plesk.EnvUsername, Secret: true},
			{Name: plesk.EnvPassword, Secret: true},
		},
		public: map[string]string{plesk.EnvServerBaseURL: plesk.EnvServerBaseURL},
		files:  []acmeHelperFile{fieldFile(plesk.EnvUsername+"_FILE", plesk.EnvUsername), fieldFile(plesk.EnvPassword+"_FILE", plesk.EnvPassword)},
		check:  httpsFields(plesk.EnvServerBaseURL),
		start:  func() (challenge.Provider, error) { return plesk.NewDNSProvider() },
	},
	// TransIP opens the private key at the path TRANSIP_PRIVATE_KEY_PATH names.
	"transip": {
		fields: []ACMEField{
			{Name: transip.EnvAccountName, Secret: true},
			{Name: transip.EnvPrivateKeyPath, Secret: true, File: true},
		},
		files: []acmeHelperFile{fieldFile(transip.EnvAccountName+"_FILE", transip.EnvAccountName), contentFile(transip.EnvPrivateKeyPath, transip.EnvPrivateKeyPath)},
		start: func() (challenge.Provider, error) { return transip.NewDNSProvider() },
	},
	// HyperOne reads its passport (the service account's private key) from the path
	// HYPERONE_PASSPORT_LOCATION names.
	"hyperone": {
		fields: []ACMEField{
			{Name: hyperone.EnvPassportLocation, Secret: true, File: true},
			{Name: hyperone.EnvLocationID, Optional: true},
			{Name: hyperone.EnvAPIUrl, Optional: true},
		},
		public: map[string]string{hyperone.EnvLocationID: hyperone.EnvLocationID, hyperone.EnvAPIUrl: hyperone.EnvAPIUrl},
		files:  []acmeHelperFile{contentFile(hyperone.EnvPassportLocation, hyperone.EnvPassportLocation)},
		check:  httpsFields(hyperone.EnvAPIUrl),
		start:  func() (challenge.Provider, error) { return hyperone.NewDNSProvider() },
	},
	// Amazon Lightsail takes its credentials only from the AWS default credential chain: here the
	// shared credentials and config files, both the same memory file; the instance metadata
	// service is off so the chain never falls through to the host's own role.
	"lightsail": {
		fields: []ACMEField{
			{Name: "AWS_ACCESS_KEY_ID", Secret: true},
			{Name: "AWS_SECRET_ACCESS_KEY", Secret: true},
			{Name: "AWS_SESSION_TOKEN", Secret: true, Optional: true},
			{Name: lightsail.EnvRegion, Optional: true},
			{Name: lightsail.EnvDNSZone},
		},
		public: map[string]string{lightsail.EnvRegion: lightsail.EnvRegion, lightsail.EnvDNSZone: lightsail.EnvDNSZone},
		fixed:  map[string]string{"AWS_EC2_METADATA_DISABLED": "true"},
		files:  []acmeHelperFile{{envs: []string{"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"}, compose: awsSharedCredentials}},
		start:  func() (challenge.Provider, error) { return lightsail.NewDNSProvider() },
	},
}

// designateCloudsFile is the clouds file of one cloud entry. JSON is YAML, so every value is
// quoted and escaped by the encoder: a field cannot add a key.
func designateCloudsFile(v map[string]string) ([]byte, error) {
	auth := map[string]string{}
	for field, key := range map[string]string{
		"OS_AUTH_URL": "auth_url", "OS_PROJECT_ID": "project_id", "OS_PROJECT_NAME": "project_name",
		"OS_USER_DOMAIN_NAME": "user_domain_name", "OS_PROJECT_DOMAIN_NAME": "project_domain_name",
		"OS_USERNAME": "username", "OS_USER_ID": "user_id", "OS_PASSWORD": "password",
		"OS_APPLICATION_CREDENTIAL_ID": "application_credential_id", "OS_APPLICATION_CREDENTIAL_NAME": "application_credential_name",
		"OS_APPLICATION_CREDENTIAL_SECRET": "application_credential_secret",
	} {
		if value := v[field]; value != "" {
			auth[key] = value
		}
	}
	authType := "v3password"
	if v["OS_APPLICATION_CREDENTIAL_SECRET"] != "" {
		authType = "v3applicationcredential"
	}
	return json.Marshal(map[string]any{"clouds": map[string]any{acmeDesignateCloud: map[string]any{
		"auth": auth, "auth_type": authType, "region_name": v["OS_REGION_NAME"], "identity_api_version": "3",
	}}})
}

// awsSharedCredentials is the default profile of an AWS shared credentials file. An INI value
// cannot be quoted, so a value that could start another line, a comment or a key is refused.
func awsSharedCredentials(v map[string]string) ([]byte, error) {
	var b strings.Builder
	b.WriteString("[default]\n")
	for _, field := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
		value := v[field]
		if value == "" {
			continue
		}
		for _, r := range value {
			if r <= ' ' || r > '~' || r == '#' || r == ';' {
				return nil, errors.New("invalid DNS provider field")
			}
		}
		b.WriteString(strings.ToLower(field) + " = " + value + "\n")
	}
	return []byte(b.String()), nil
}

// dns01HelperEnv is the helper's whole environment: nothing the definition does not name.
func dns01HelperEnv(name string, def acmeHelperDefinition, values map[string]string, lookup func(string) (string, bool)) []string {
	env := []string{dns01HelperProviderEnv + "=" + name, dns01HelperFilesEnv + "=" + strconv.Itoa(len(def.files))}
	for _, key := range dns01HelperPassThrough {
		value, ok := lookup(key)
		if !ok || value == "" {
			continue
		}
		if strings.HasSuffix(strings.ToUpper(key), "_PROXY") && key != "NO_PROXY" && key != "no_proxy" && !dns01ProxyWithoutCredentials(value) {
			continue
		}
		env = append(env, key+"="+value)
	}
	for key, value := range def.fixed {
		env = append(env, key+"="+value)
	}
	for field, key := range def.public {
		if value := values[field]; value != "" {
			env = append(env, key+"="+value)
		}
	}
	for i, file := range def.files {
		for _, key := range file.envs {
			env = append(env, key+"=/proc/self/fd/"+strconv.Itoa(dns01FirstFileFD+i))
		}
	}
	return env
}

// dns01ProxyWithoutCredentials reports whether a proxy variable names a proxy and nothing else,
// read the way net/http reads it: golang.org/x/net/http/httpproxy prepends http:// to a value
// with no scheme or no host, so "user:pass@proxy:3128" (which url.Parse takes as scheme "user"
// and an opaque rest, with no user information) still authenticates there. A value is kept only
// as scheme://host[:port] with an http, https, socks5 or socks5h scheme, no user information, no
// opaque part, path, query or fragment, and no "@" anywhere: user information always needs one.
func dns01ProxyWithoutCredentials(value string) bool {
	if strings.Contains(value, "@") {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" {
		u, err = url.Parse("http://" + value)
	}
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return true
	}
	return false
}

// dns01Request and dns01Reply are one line each of the helper protocol. A reply carries a fixed
// code, never the text of an upstream error.
type dns01Request struct {
	Op      string   `json:"op"`
	Files   [][]byte `json:"files,omitempty"`
	Domain  string   `json:"domain,omitempty"`
	Token   string   `json:"token,omitempty"`
	KeyAuth string   `json:"key_auth,omitempty"`
}

type dns01Reply struct {
	Ready    bool          `json:"ready,omitempty"`
	OK       bool          `json:"ok,omitempty"`
	Code     string        `json:"code,omitempty"`
	Timeout  time.Duration `json:"timeout,omitempty"`
	Interval time.Duration `json:"interval,omitempty"`
}

// The helper's fixed codes and the engine's fixed errors for them.
const (
	dns01CodeConfigure = "configure"
	dns01CodePresent   = "present"
	dns01CodeCleanUp   = "cleanup"
	dns01CodeProtocol  = "protocol"
)

var (
	errDNS01Configure = errors.New("could not configure the DNS provider; check its fields")
	errDNS01Present   = errors.New("the DNS provider did not publish the challenge record")
	errDNS01CleanUp   = errors.New("the DNS provider did not remove the challenge record")
	errDNS01Helper    = errors.New("the DNS-01 helper stopped")
)

// dns01Conn is the engine's end of the socket pair.
type dns01Conn interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

// dns01HelperProvider is the engine's view of a provider that runs in the DNS-01 helper. Close
// ends the helper; the caller closes it once the certificate is issued or refused.
type dns01HelperProvider struct {
	mu                sync.Mutex
	conn              dns01Conn
	lines             *lineReader
	wait              func(time.Duration)
	timeout, interval time.Duration
	closed            bool
}

var (
	_ challenge.Provider        = (*dns01HelperProvider)(nil)
	_ challenge.ProviderTimeout = (*dns01HelperProvider)(nil)
	_ io.Closer                 = (*dns01HelperProvider)(nil)
)

// startHelperProvider builds the memory files' content, starts the helper and configures it.
func startHelperProvider(name string, def acmeHelperDefinition, values map[string]string) (challenge.Provider, error) {
	if def.check != nil {
		if err := def.check(values); err != nil {
			return nil, errDNS01Configure
		}
	}
	files := make([][]byte, 0, len(def.files))
	defer func() {
		for _, f := range files {
			clear(f)
		}
	}()
	for _, f := range def.files {
		data, err := f.compose(values)
		if err != nil {
			return nil, errDNS01Configure
		}
		files = append(files, data)
	}
	p, err := startDNS01Helper(dns01HelperEnv(name, def, values, os.LookupEnv), files)
	if err != nil {
		return nil, errDNS01Configure
	}
	return p, nil
}

// exchange sends one request and reads its reply within dns01OpTimeout. A failed exchange (a
// deadline, a broken socket) ends the helper: a late reply would otherwise answer the next request.
func (p *dns01HelperProvider) exchange(req dns01Request) (dns01Reply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return dns01Reply{}, errDNS01Helper
	}
	reply, err := p.exchangeLocked(req)
	if err != nil {
		_ = p.shutLocked()
	}
	return reply, err
}

func (p *dns01HelperProvider) exchangeLocked(req dns01Request) (dns01Reply, error) {
	if err := p.conn.SetDeadline(time.Now().Add(dns01OpTimeout)); err != nil {
		return dns01Reply{}, errDNS01Helper
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return dns01Reply{}, errDNS01Helper
	}
	line := make([]byte, len(raw)+1)
	copy(line, raw)
	line[len(raw)] = '\n'
	clear(raw)
	_, err = p.conn.Write(line)
	clear(line)
	if err != nil {
		return dns01Reply{}, errDNS01Helper
	}
	return p.lines.reply()
}

func (p *dns01HelperProvider) Present(domain, token, keyAuth string) error {
	reply, err := p.exchange(dns01Request{Op: dns01CodePresent, Domain: domain, Token: token, KeyAuth: keyAuth})
	if err != nil {
		return err
	}
	if !reply.OK {
		return errDNS01Present
	}
	return nil
}

func (p *dns01HelperProvider) CleanUp(domain, token, keyAuth string) error {
	reply, err := p.exchange(dns01Request{Op: dns01CodeCleanUp, Domain: domain, Token: token, KeyAuth: keyAuth})
	if err != nil {
		return err
	}
	if !reply.OK {
		return errDNS01CleanUp
	}
	return nil
}

// Timeout is the provider's own propagation timeout and interval, as the helper reported them,
// or lego's defaults for a provider that names none.
func (p *dns01HelperProvider) Timeout() (timeout, interval time.Duration) {
	if p.timeout > 0 && p.interval > 0 {
		return p.timeout, p.interval
	}
	return dns01.DefaultPropagationTimeout, dns01.DefaultPollingInterval
}

// Close ends the helper: it exits when its end of the socket closes, and is killed after a
// grace period.
func (p *dns01HelperProvider) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shutLocked()
}

// shutLocked closes the engine's end and waits for the helper, killing it after a grace period.
func (p *dns01HelperProvider) shutLocked() error {
	if p.closed {
		return nil
	}
	p.closed = true
	err := p.conn.Close()
	if p.wait != nil {
		p.wait(5 * time.Second)
	}
	return err
}

// lineReader reads the helper's replies, one bounded line each.
type lineReader struct {
	r   io.Reader
	buf []byte
}

func (l *lineReader) line() ([]byte, error) {
	for {
		if i := bytes.IndexByte(l.buf, '\n'); i >= 0 {
			out := l.buf[:i]
			l.buf = l.buf[i+1:]
			return out, nil
		}
		if len(l.buf) > dns01MaxMessage {
			return nil, errDNS01Helper
		}
		chunk := make([]byte, 4096)
		n, err := l.r.Read(chunk)
		l.buf = append(l.buf, chunk[:n]...)
		clear(chunk)
		if err != nil && n == 0 {
			return nil, err
		}
	}
}

func (l *lineReader) reply() (dns01Reply, error) {
	raw, err := l.line()
	if err != nil {
		return dns01Reply{}, errDNS01Helper
	}
	var reply dns01Reply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return dns01Reply{}, errDNS01Helper
	}
	return reply, nil
}
