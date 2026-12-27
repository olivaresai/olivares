// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

const antigravitySignInInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientInfo":{"name":"olivares","version":"1"},"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}` + "\n"

var antigravityGCPProjectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// validateAntigravitySignInOptions validates gcp_project and gcp_location before
// touching disk or spawning a login child.
func validateAntigravitySignInOptions(driver, method, gcpProject, gcpLocation string) (string, string, string, error) {
	project := strings.TrimSpace(gcpProject)
	location := strings.TrimSpace(gcpLocation)
	if driver != "antigravity" {
		if project != "" || location != "" {
			return method, "", "", errors.New("gcp_project and gcp_location are only supported for Antigravity sign-in.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		return method, "", "", nil
	}
	resolved := strings.TrimSpace(method)
	if resolved == "" {
		resolved = "oauth-personal"
	}
	needsGCP := resolved == "oauth-business" || resolved == "agent-platform"
	if needsGCP && (project == "" || location == "") {
		return "", "", "", errors.New("Provide both gcp_project and gcp_location for Gemini Enterprise and Vertex AI sign-in.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	if project != "" && !antigravityGCPProjectPattern.MatchString(project) {
		return "", "", "", errors.New("gcp_project must be a valid Google Cloud project ID (6 to 30 lowercase letters, digits or hyphens).") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	if location != "" {
		if _, err := driverfacts.VertexEndpointForLocation(location); err != nil {
			return "", "", "", errors.New("gcp_location must be a valid Google Cloud region (for example us-central1 or global).") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
	}
	return resolved, project, location, nil
}

// writeAntigravitySignInSettings persists auth.type and optional gcp.project /
// gcp.location inside <configDir>/antigravity-acp/settings.json under 0600 permissions.
func writeAntigravitySignInSettings(configDir, method, project, location string) error {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll("antigravity-acp", 0o700); err != nil {
		return err
	}
	settingsRel := filepath.Join("antigravity-acp", "settings.json")
	doc := map[string]any{}
	if existing, err := readAntigravityFile(root, settingsRel); err == nil {
		if json.Unmarshal(existing, &doc) != nil || doc == nil {
			return errors.New("existing Antigravity settings.json is unreadable")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	doc["auth"] = map[string]any{"type": method}
	if project != "" && location != "" {
		doc["gcp"] = map[string]any{"project": project, "location": location}
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	f, err := root.OpenFile(settingsRel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	_, werr := f.Write(encoded)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// inspectAntigravityHome checks <configDir>/antigravity-acp/settings.json and
// acp_token.json via os.OpenRoot without spawning agy_acp_server.par. Vertex AI has no token
// file: it is signed in when the account has Google Cloud credentials, and Reason says what is
// wrong with them otherwise. Google is not asked here (checkAntigravityVertex). namedHome is
// antigravityNamedHome's answer.
func inspectAntigravityHome(out SignInStatus, configDir, namedHome string) (SignInStatus, error) {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil
		}
		return out, errSignInStatus
	}
	defer root.Close()

	settings, err := readAntigravitySettings(root)
	if err != nil {
		return out, err
	}
	if settings.authType == antigravityCloudMethod {
		if settings.cloudProject() {
			switch _, err := readGoogleCredentials(configDir, namedHome); {
			case err == nil:
				out.SignedIn, out.Method = true, antigravityVertexMethod
			case errors.Is(err, fs.ErrNotExist):
				out.Reason = antigravityVertexNoFile
			default:
				out.Reason = antigravityVertexBad + err.Error() + "."
			}
		}
		return out, nil
	}

	rawToken, err := readAntigravityFile(root, filepath.Join("antigravity-acp", "acp_token.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, errSignInStatus
	}
	if !antigravityTokenObjectPresent(rawToken) {
		return out, nil
	}
	out.SignedIn = true
	switch settings.authType {
	case "oauth-business":
		out.Method = "Gemini Enterprise"
	default:
		out.Method = "Google account"
	}
	return out, nil
}

// antigravityCloudMethod is the sign-in method of Antigravity on a cloud project (Vertex AI).
const antigravityCloudMethod = "agent-platform"

// antigravitySettings is what Antigravity's settings say of its sign-in: the method and, for a
// cloud project, which one and where. They hold no login.
type antigravitySettings struct{ authType, project, location string }

// readAntigravitySettings reads antigravity-acp/settings.json; without the file nothing is set.
func readAntigravitySettings(root *os.Root) (antigravitySettings, error) {
	raw, err := readAntigravityFile(root, filepath.Join("antigravity-acp", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return antigravitySettings{}, nil
	}
	if err != nil {
		return antigravitySettings{}, errSignInStatus
	}
	var cfg struct {
		Auth struct {
			Type string `json:"type"`
		} `json:"auth"`
		GCP struct {
			Project  string `json:"project"`
			Location string `json:"location"`
		} `json:"gcp"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return antigravitySettings{}, errSignInStatus
	}
	return antigravitySettings{strings.TrimSpace(cfg.Auth.Type), strings.TrimSpace(cfg.GCP.Project), strings.TrimSpace(cfg.GCP.Location)}, nil
}

// cloudProject reports a sign-in with a cloud project that is one, in a region that is one.
func (s antigravitySettings) cloudProject() bool {
	if s.authType != antigravityCloudMethod || !antigravityGCPProjectPattern.MatchString(s.project) {
		return false
	}
	_, err := driverfacts.VertexEndpointForLocation(s.location)
	return err == nil
}

func readAntigravityFile(root *os.Root, rel string) ([]byte, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errSignInStatus
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, errSignInStatus
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(raw) > 1<<20 {
		return nil, errSignInStatus
	}
	return raw, nil
}

// antigravityTokenObjectPresent verifies structural presence of a non-empty token
// field without retaining, logging or returning any credential material.
func antigravityTokenObjectPresent(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return false
	}
	for _, key := range []string{"access_token", "refresh_token", "id_token", "token"} {
		val, ok := fields[key]
		if !ok || len(val) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(val, &s) == nil && strings.TrimSpace(s) != "" {
			clear(fields)
			return true
		}
	}
	clear(fields)
	return false
}

func enforceAntigravityTokenMode(configDir string) error {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return err
	}
	defer root.Close()
	rel := filepath.Join("antigravity-acp", "acp_token.json")
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("acp_token.json is not a regular file")
	}
	f, err := root.OpenFile(rel, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	chmodErr := f.Chmod(0o600)
	closeErr := f.Close()
	if chmodErr != nil {
		return chmodErr
	}
	return closeErr
}

// parseAntigravityAuthURL validates Google's OAuth authorization URL and extracts
// the loopback callback host, port, path and CSRF state parameter.
func parseAntigravityAuthURL(raw string) (cleanURL, callbackHost string, port int, callbackPath, state string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "accounts.google.com" || u.User != nil {
		return "", "", 0, "", "", false
	}
	q := u.Query()
	expectedState := strings.TrimSpace(q.Get("state"))
	redirectRaw := strings.TrimSpace(q.Get("redirect_uri"))
	if expectedState == "" || redirectRaw == "" {
		return "", "", 0, "", "", false
	}
	redir, err := url.Parse(redirectRaw)
	if err != nil || redir.Scheme != "http" || redir.User != nil {
		return "", "", 0, "", "", false
	}
	host := redir.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return "", "", 0, "", "", false
	}
	p, err := strconv.Atoi(redir.Port())
	if err != nil || p < 1024 || p > 65535 {
		return "", "", 0, "", "", false
	}
	cbPath := redir.Path
	if cbPath == "" {
		cbPath = "/"
	}
	if !strings.HasPrefix(cbPath, "/") || strings.Contains(cbPath, "..") {
		return "", "", 0, "", "", false
	}
	return raw, host, p, cbPath, expectedState, true
}

func (m *Module) antigravitySignInResponse(s *SignIn, line string) bool {
	var response struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(line), &response) != nil || response.JSONRPC != "2.0" || (response.ID != 1 && response.ID != 2) {
		return false
	}
	failFlow := func(msg string) {
		if msg == "" {
			msg = "Antigravity could not complete its sign-in. Start it again."
		}
		m.finishSignIn(s.ID, signInFailed, msg)
		s.cancel()
	}
	m.mu.Lock()
	stage := s.geminiStage
	wantMethod := s.agyMethod
	m.mu.Unlock()
	if response.ID != stage || len(response.Error) != 0 || len(response.Result) == 0 || response.Result[0] != '{' {
		failFlow("")
		return true
	}
	if response.ID == 1 {
		var init struct {
			ProtocolVersion int `json:"protocolVersion"`
			AuthMethods     []struct {
				ID string `json:"id"`
			} `json:"authMethods"`
		}
		if json.Unmarshal(response.Result, &init) != nil || init.ProtocolVersion != 1 {
			failFlow("")
			return true
		}
		if wantMethod == "" {
			wantMethod = "oauth-personal"
		}
		offered := false
		for _, am := range init.AuthMethods {
			if am.ID == wantMethod {
				offered = true
				break
			}
		}
		if !offered {
			failFlow("This Antigravity version does not offer sign-in method " + wantMethod + ".")
			return true
		}
		authReq, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "authenticate",
			"params":  map[string]string{"methodId": wantMethod},
		})
		if err != nil {
			failFlow("")
			return true
		}
		m.mu.Lock()
		s.geminiStage = 2
		m.mu.Unlock()
		if _, err := s.stdin.Write(append(authReq, '\n')); err != nil {
			failFlow("")
		}
		return true
	}
	if err := enforceAntigravityTokenMode(s.configDir); err != nil {
		failFlow("Antigravity wrote an unreadable credential file. Start the sign-in again.")
		return true
	}
	status, err := inspectAntigravityHome(SignInStatus{}, s.configDir, s.agyNamedHome)
	if err != nil || !status.SignedIn {
		failFlow("")
		return true
	}
	m.finishSignIn(s.ID, signInDone, "")
	s.cancel()
	return true
}

// parseAntigravityCallbackInput validates a pasted localhost redirect URL or raw
// query string against the server-pinned port, path and CSRF state.
func parseAntigravityCallbackInput(raw string, pinnedPort int, pinnedPath, expectedState string) (string, error) {
	if pinnedPort < 1024 || pinnedPort > 65535 || expectedState == "" {
		return "", errors.New("sign-in callback state is unavailable")
	}
	if pinnedPath == "" {
		pinnedPath = "/"
	}
	trimmed := strings.TrimSpace(raw)
	var q url.Values
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", errors.New("Paste the full http://localhost redirect URL from your browser's address bar.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		if u.Scheme != "http" {
			return "", errors.New("The redirect URL must use http://localhost or http://127.0.0.1.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		if u.User != nil {
			return "", errors.New("The redirect URL must not contain credentials.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		host := u.Hostname()
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", errors.New("The redirect URL host must be localhost, 127.0.0.1 or [::1].") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		gotPort, err := strconv.Atoi(u.Port())
		if err != nil || gotPort != pinnedPort {
			return "", errors.New("The redirect URL port does not match this active sign-in session.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		gotPath := u.Path
		if gotPath == "" {
			gotPath = "/"
		}
		if gotPath != pinnedPath {
			return "", errors.New("The redirect URL path does not match this active sign-in session.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		vals, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "", errors.New("The redirect URL query string could not be parsed.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		q = vals
	} else {
		queryText := strings.TrimPrefix(trimmed, "?")
		if strings.HasPrefix(trimmed, "//") || strings.ContainsAny(queryText, "\\@") {
			return "", errors.New("Paste the full http://localhost redirect URL or its ?code=...&state=... query string.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		vals, err := url.ParseQuery(queryText)
		if err != nil {
			return "", errors.New("The callback query string could not be parsed.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		q = vals
	}
	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		return "", errors.New("The Google authorization page reported an error; start the sign-in again.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	gotCode := strings.TrimSpace(q.Get("code"))
	gotState := strings.TrimSpace(q.Get("state"))
	if gotCode == "" || len(gotCode) > 1536 {
		return "", errors.New("The pasted redirect URL is missing the authorization code.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	if gotState == "" || subtle.ConstantTimeCompare([]byte(gotState), []byte(expectedState)) != 1 {
		return "", errors.New("The redirect URL state does not match this active sign-in session.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	return gotCode, nil
}

// withoutCallbackURL returns the cause inside an error of net/http or net/url. The text of those
// errors repeats the request URL, and the URL of a callback holds the authorization code and the state.
func withoutCallbackURL(err error) error {
	var withURL *url.Error
	if errors.As(err, &withURL) {
		return withURL.Err
	}
	return err
}

func (m *Module) submitAntigravityCode(w http.ResponseWriter, r *http.Request, id model.ID, owner, pasted string) {
	m.mu.Lock()
	s, ok := m.signIns[id]
	ok = ok && s.owner == owner && s.Driver == "antigravity"
	if !ok {
		m.mu.Unlock()
		fail(w, 404, "not_found", "This sign-in is no longer running. Start it again.")
		return
	}
	if s.State != signInNeedCode || s.agyCallbackUsed || s.agyCallbackInFlight {
		m.mu.Unlock()
		fail(w, 409, "not_waiting", "This sign-in is not waiting for a redirect URL.")
		return
	}
	pinnedHost := s.agyCallbackHost
	pinnedPort := s.agyCallbackPort
	pinnedPath := s.agyCallbackPath
	expectedState := s.agyExpectedState
	m.mu.Unlock()

	authCode, err := parseAntigravityCallbackInput(pasted, pinnedPort, pinnedPath, expectedState)
	if err != nil {
		fail(w, 400, "bad_request", err.Error())
		return
	}

	m.mu.Lock()
	s, ok = m.signIns[id]
	ok = ok && s.owner == owner && s.Driver == "antigravity"
	if !ok {
		m.mu.Unlock()
		fail(w, 404, "not_found", "This sign-in is no longer running. Start it again.")
		return
	}
	if s.State != signInNeedCode || s.agyCallbackUsed || s.agyCallbackInFlight {
		m.mu.Unlock()
		fail(w, 409, "not_waiting", "This sign-in callback has already been submitted.")
		return
	}
	s.agyCallbackInFlight = true
	s.State, s.Message = signInChecking, ""
	childOwner := s.childOwner
	m.mu.Unlock()

	accepted, err := deliverOwnedLoopbackCallback(r.Context(), childOwner, pinnedHost, pinnedPort, pinnedPath, authCode, expectedState)

	m.mu.Lock()
	if cur, still := m.signIns[id]; still && cur == s {
		// The tool is ended as soon as it reports that it signed in, and its answer to the
		// callback can be lost with it. The callback did its work all the same.
		accepted = accepted || cur.State == signInDone
		cur.agyCallbackInFlight = false
		if accepted {
			cur.agyCallbackUsed = true
		} else if cur.State == signInChecking {
			cur.State = signInNeedCode
		}
	}
	m.mu.Unlock()

	if !accepted {
		if errors.Is(err, errSignInCallbackListenerMissing) || errors.Is(err, errSignInCallbackListenerMismatch) {
			fail(w, 409, "callback_not_ready", "The sign-in process is not listening for the callback on this node. Wait a moment and try again, or start the sign-in again.")
			return
		}
		slog.Warn("antigravity sign-in callback delivery failed", "sign_in_id", id.String(), "err", err)
		fail(w, 502, "callback_failed", "The sign-in process did not accept the callback on this node. Try again, or start the sign-in again.")
		return
	}
	write(w, 202, m.waitForOutcome(r.Context(), id, 20*time.Second))
}

var antigravityProbeModels = []ProviderModel{
	{ID: "gemini-4-neon", Name: "Gemini 4 Neon"},
	{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon"},
	{ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen"},
	{ID: "gemini-4-argon", Name: "Gemini 4 Argon"},
	{ID: "gemini-pro-orchestrator-neon", Name: "Gemini Pro Orchestrator Neon"},
	{ID: "gemini-pro-orchestrator", Name: "Gemini Pro Orchestrator"},
	{ID: "gemini-pro-orchestrator-argon", Name: "Gemini Pro Orchestrator Argon"},
	{ID: "gemini-3.8-flash", Name: "Gemini 3.8 Flash"},
}

func (p *prober) antigravityNamedHome() string {
	if p.own {
		return ""
	}
	return antigravityNamedHome("antigravity", p.snap.Instance, envValue(p.env, "HOME"))
}

func (p *prober) antigravity() error {
	p.sources = append(p.sources, "antigravity-acp/settings.json")
	p.snap.Version = p.installedVersion("antigravity")
	st, err := inspectAntigravityHome(SignInStatus{}, p.cfgDir, p.antigravityNamedHome())
	if err != nil {
		return err
	}
	if !st.SignedIn {
		p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand("antigravity")
		return nil
	}
	p.snap.State, p.snap.AuthMethod = stateReady, st.Method
	p.snap.Models = append(p.snap.Models, antigravityProbeModels...)
	p.applyQuotaTelemetry("antigravity")
	if st.Method == antigravityVertexMethod {
		p.note("Vertex AI: this account has Google Cloud credentials. The sign-in asks Google about them; this read does not.")
	} else {
		p.note("Antigravity sign-in inspected from local file credentials without unpacking the archive.")
	}
	return nil
}
