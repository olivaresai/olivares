// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// Antigravity's Vertex AI method has no login of its own: the tool reads Google Cloud
// Application Default Credentials, a file the person makes with gcloud, and it says that they
// are missing only in the first turn. So the sign-in looks for that file in the account's
// folder and asks Google with it before it saves anything.
//
// The file is in a folder a session can write. Nothing in it chooses where the engine connects
// or what it runs: its token_uri and every other address, file or command it names are not
// read, and the token is asked at Google's own address.

const (
	googleTokenURL     = "https://oauth2.googleapis.com/token" //nolint:gosec // G101: an address, not a credential
	googleCloudScope   = "https://www.googleapis.com/auth/cloud-platform"
	googleCheckTimeout = 20 * time.Second

	antigravityVertexMethod = "Vertex AI (Agent Platform)"
	antigravityVertexNoFile = "Vertex AI needs Google Cloud credentials and this account has none: " + driverfacts.AntigravityGoogleCredentialsFile + " is not in its .gemini folder on this server."
	antigravityVertexBad    = "The Google Cloud credentials of this account (" + driverfacts.AntigravityGoogleCredentialsFile + ") cannot be used: "
)

// gcloudCredentialsFile is where gcloud keeps the credentials, under HOME.
var gcloudCredentialsFile = filepath.Join(".config", "gcloud", "application_default_credentials.json")

// googleQuotaProject is a project ID or number, as the file's quota_project_id: it goes in a
// request header.
var googleQuotaProject = regexp.MustCompile(`^[a-z0-9][a-z0-9:.-]{0,62}$`)

// antigravityVertexModels are asked in turn: not every model is in every region.
var antigravityVertexModels = []string{"gemini-4-carbon", "gemini-3.8-flash", "gemini-3.5-flash", "gemini-4-argon"}

// googleCredentials are the fields of the file this engine uses.
type googleCredentials struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	ClientEmail  string `json:"client_email"`
	PrivateKey   string `json:"private_key"`
	PrivateKeyID string `json:"private_key_id"`
	QuotaProject string `json:"quota_project_id"`
}

// googleCredentialsError says what is wrong with the file, for the person.
type googleCredentialsError string

func (e googleCredentialsError) Error() string { return string(e) }

// antigravityNamedHome is the HOME whose gcloud folder counts for an account: a named
// account's session runs in the account's own HOME. The default sign-in's session does not,
// so for it only the file in the configuration folder counts.
func antigravityNamedHome(driver, accountRef, home string) string {
	if accountRef == "" || accountRef == driver || accountRef == driverfacts.OlivaresLoginInstance(driver) {
		return ""
	}
	return home
}

// readGoogleCredentials reads the account's credentials file, or answers fs.ErrNotExist.
// namedHome is antigravityNamedHome's answer.
func readGoogleCredentials(configDir, namedHome string) (googleCredentials, error) {
	var creds googleCredentials
	raw, err := readFileUnder(configDir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile))
	if errors.Is(err, fs.ErrNotExist) && namedHome != "" {
		raw, err = readFileUnder(namedHome, gcloudCredentialsFile)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return creds, fs.ErrNotExist
	}
	if err != nil {
		return creds, googleCredentialsError("it must be a regular file of at most 1 MiB that the server's own user can read")
	}
	defer clear(raw)
	if json.Unmarshal(raw, &creds) != nil {
		return googleCredentials{}, googleCredentialsError("it is not a JSON file from Google Cloud")
	}
	return creds, creds.complete()
}

func readFileUnder(dir, rel string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readAntigravityFile(root, rel)
}

// complete says whether the file has what its type needs.
func (c googleCredentials) complete() error {
	switch c.Type {
	case "authorized_user":
		if c.ClientID == "" || c.ClientSecret == "" || c.RefreshToken == "" {
			return googleCredentialsError("client_id, client_secret or refresh_token is missing")
		}
	case "service_account":
		if c.ClientEmail == "" || c.PrivateKey == "" {
			return googleCredentialsError("client_email or private_key is missing")
		}
		if !rsaKey(c.PrivateKey) {
			return googleCredentialsError("its private_key is not a key this server can read")
		}
	case "impersonated_service_account", "external_account", "external_account_authorized_user":
	default:
		return googleCredentialsError("it is not a user's credentials or a service account key")
	}
	return nil
}

func rsaKey(text string) bool {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return false
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		_, ok := key.(*rsa.PrivateKey)
		return ok
	}
	_, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	return err == nil
}

// vertexRefusal is a check of the Vertex AI sign-in that did not pass: Google's answer or a
// file that is missing (refused), or a check that could not be made.
type vertexRefusal struct {
	message string
	refused bool
}

// checkAntigravityVertex asks Google whether the account's credentials work for project at
// location: a token, then a token count, which runs no model. nil means they do.
func (m *Module) checkAntigravityVertex(ctx context.Context, target signInTarget, configDir, home string) *vertexRefusal {
	creds, err := readGoogleCredentials(configDir, antigravityNamedHome(target.driver, target.accountRef, home))
	if errors.Is(err, fs.ErrNotExist) {
		if target.owner != "" {
			return &vertexRefusal{antigravityVertexNoFile + " Make the file with «gcloud auth application-default login», ask an administrator of this server to put it there, then sign in again.", true}
		}
		return &vertexRefusal{"Vertex AI needs Google Cloud credentials and this account has none. Run «gcloud auth application-default login», copy the file it makes to " +
			filepath.Join(configDir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile)) +
			" on this server, readable by the server's own user, then sign in again.", true}
	}
	if err != nil {
		return &vertexRefusal{antigravityVertexBad + err.Error() + ".", true}
	}
	ctx, cancel := context.WithTimeout(ctx, googleCheckTimeout)
	defer cancel()
	client := m.googleClient()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	var source oauth2.TokenSource
	switch creds.Type {
	case "authorized_user":
		source = (&oauth2.Config{
			ClientID: creds.ClientID, ClientSecret: creds.ClientSecret, Scopes: []string{googleCloudScope},
			Endpoint: oauth2.Endpoint{TokenURL: googleTokenURL, AuthStyle: oauth2.AuthStyleInParams},
		}).TokenSource(ctx, &oauth2.Token{RefreshToken: creds.RefreshToken})
	case "service_account":
		source = (&jwt.Config{
			Email: creds.ClientEmail, PrivateKey: []byte(creds.PrivateKey), PrivateKeyID: creds.PrivateKeyID,
			Scopes: []string{googleCloudScope}, TokenURL: googleTokenURL,
		}).TokenSource(ctx)
	default:
		return &vertexRefusal{antigravityVertexBad + "this server can check a user's credentials or a service account key, and the file is of type " + creds.Type + ".", true}
	}
	token, err := source.Token()
	if err != nil {
		var answer *oauth2.RetrieveError
		if errors.As(err, &answer) && answer.Response != nil && googleRefused(answer.Response.StatusCode) {
			return &vertexRefusal{"Google did not accept the credentials of this account: " + creds.safe(googleSentence(answer.Body), "") + ".", true}
		}
		return vertexUnchecked("token", err)
	}
	endpoint, err := driverfacts.VertexEndpointForLocation(target.gcpLocation)
	if err != nil {
		return &vertexRefusal{"gcp_location must be a valid Google Cloud region (for example us-central1 or global).", true}
	}
	where := "in project " + target.gcpProject + " at " + target.gcpLocation
	for _, model := range antigravityVertexModels {
		status, body, err := countVertexTokens(ctx, client, endpoint, target, model, token.AccessToken, creds.QuotaProject)
		switch {
		case err != nil:
			return vertexUnchecked("count", err)
		case status == http.StatusOK:
			return nil
		case status == http.StatusNotFound:
			continue
		case googleRefused(status):
			return &vertexRefusal{"Google refused Vertex AI " + where + ": " + creds.safe(googleSentence(body), token.AccessToken) + ".", true}
		default:
			return vertexUnchecked("count", errors.New(http.StatusText(status)))
		}
	}
	return &vertexRefusal{"Google found none of Antigravity's models " + where + ". Check the project and the region.", true}
}

// googleRefused says whether status is Google's answer about the credentials or the project,
// and not a limit or a fault that passes.
func googleRefused(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

func vertexUnchecked(step string, err error) *vertexRefusal {
	slog.Warn("the Vertex AI sign-in of Antigravity could not be checked", "step", step, "error", redact.Clean(err.Error()))
	return &vertexRefusal{"This server could not ask Google about these credentials, so nothing was saved. Check that it reaches oauth2.googleapis.com and Vertex AI, then sign in again.", false}
}

// googleClient reaches Google as the engine's other calls do: through its proxy and under its
// outbound rules. It follows no redirect.
func (m *Module) googleClient() *http.Client {
	transport := m.googleTransport
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &http.Client{Transport: transport, Timeout: googleCheckTimeout / 2,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func countVertexTokens(ctx context.Context, client *http.Client, endpoint string, target signInTarget, model, token, quotaProject string) (int, []byte, error) {
	address := endpoint + "/v1/projects/" + url.PathEscape(target.gcpProject) + "/locations/" + url.PathEscape(strings.ToLower(target.gcpLocation)) +
		"/publishers/google/models/" + model + ":countTokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if googleQuotaProject.MatchString(quotaProject) {
		req.Header.Set("X-Goog-User-Project", quotaProject)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, body, err
}

// googleSentence is what Google's error answer says: the token endpoint's error and
// error_description, or an API's error.message.
func googleSentence(body []byte) string {
	var answer struct {
		Error       json.RawMessage `json:"error"`
		Description string          `json:"error_description"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	var api struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(answer.Error, &api) == nil && api.Message != "" {
		return api.Message
	}
	var code string
	_ = json.Unmarshal(answer.Error, &code)
	return strings.Trim(code+": "+answer.Description, ": ")
}

// safe is Google's sentence on one line, bounded, without a credential in it.
func (c googleCredentials) safe(sentence, token string) string {
	for _, secret := range []string{c.ClientSecret, c.RefreshToken, token} {
		if secret != "" {
			sentence = strings.ReplaceAll(sentence, secret, "[REDACTED]")
		}
	}
	sentence = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, sentence)
	sentence = strings.TrimRight(strings.Join(strings.Fields(redact.Clean(sentence)), " "), ".")
	if len(sentence) > 2*maxReason {
		sentence = strings.ToValidUTF8(sentence[:2*maxReason], "") + "…"
	}
	if sentence == "" {
		return "it gave no reason"
	}
	return sentence
}
