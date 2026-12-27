// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

const answersKey = "OAI-ANSW1-ANSW2-ANSW3-ANSW4-ANSW5"

// answersStandIn is a stand-in of the license service honoring answersKey, named by
// $OLIVARES_LICENSE_SERVICE, on a server whose install kind switches nothing.
func answersStandIn(t *testing.T) *activationtest.Service {
	t.Helper()
	s := activationtest.New(map[string]string{answersKey: license.EditionBusiness})
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	origKind, origEuid := activateInstallKind, activateGeteuid
	t.Cleanup(func() { activateInstallKind, activateGeteuid = origKind, origEuid })
	activateInstallKind = func() string { return installUnknown }
	activateGeteuid = func() int { return 1000 }
	return s
}

func answersDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, activation.PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runLicenseCmd runs `olivares activate` (transfer says --transfer) or `olivares deactivate` with key
// on standard input.
func runLicenseCmd(t *testing.T, deactivate, transfer bool, dir, key string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := &cobra.Command{Use: "activate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	var err error
	if deactivate {
		err = runDeactivateCmd(cmd, []string{"-"}, dir, "")
	} else {
		err = runActivateCmd(cmd, []string{"-"}, transfer, dir, "")
	}
	return stdout.String() + stderr.String(), err
}

// askingRefresher is the engine's refresher on dir at a start long enough after the activation
// that it asks the license service (a start right after one does not: activation.MinAskInterval).
// It ages LastRefresh in the stored state instead of advancing only the refresher's clock, so the
// refresher and stand-in stay synchronized when verifying short-lived signed refusal proofs.
func askingRefresher(dir string) *activation.Refresher {
	_ = activation.Update(dir, func(tx *activation.Tx) error {
		if tx.State == nil || tx.State.LastRefresh.IsZero() {
			return nil
		}
		aged := *tx.State
		aged.LastRefresh = time.Now().UTC().Add(-(activation.MinAskInterval + time.Minute))
		return tx.WriteState(&aged)
	})
	return newActivationRefresher(dir, nil)
}

func activationFiles(dir string) map[string]bool {
	out := map[string]bool{}
	for _, name := range []string{licenseFileName, activation.ChannelCredentialFile, activation.RefreshStateFile} {
		_, err := os.Stat(filepath.Join(dir, name))
		out[name] = err == nil
	}
	return out
}

func requireAllFiles(t *testing.T, dir string, want bool) {
	t.Helper()
	for name, present := range activationFiles(dir) {
		if present != want {
			t.Fatalf("%s present = %v, want %v", name, present, want)
		}
	}
}

func requireErr(t *testing.T, err error, code int, out string, says ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("exit 0, want %d; output: %s", code, out)
	}
	if got := exitcode.From(err); got != code {
		t.Fatalf("exit %d, want %d: %v", got, code, err)
	}
	for _, s := range says {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("%q does not say %q", err.Error(), s)
		}
	}
}

// `olivares activate --transfer`: a malformed key, each refusal of the service with its code, an
// answer this version does not know and an unreachable service are each said as what they are, and
// none of them writes anything.
func TestActivateTransferSaysWhatTheServiceAnswered(t *testing.T) {
	refusedPage := activationtest.Answer{Status: 403, ContentType: "application/json", Body: `{"error":"rate_limited","message":"too many requests"}`}
	cases := []struct {
		name  string
		key   string
		setup func(*activationtest.Service)
		code  int
		says  []string
	}{
		{"a malformed key is not sent", "short", nil, exitcode.Usage, []string{"not an activation key", "Nothing was sent"}},
		{"an unknown key", "OAI-NOPE1-NOPE2-NOPE3-NOPE4-NOPE5", nil, exitcode.Usage, []string{"refused the key (invalid_key)"}},
		{"the service judges the request malformed", answersKey, func(s *activationtest.Service) {
			s.Set(func(s *activationtest.Service) {
				s.Answers = map[string]activationtest.Answer{"/connect/v2/activate": {Status: 400, ContentType: "application/json", Body: `{"error":"bad_request","message":"valid activation key is required"}`}}
			})
		}, exitcode.Usage, []string{"refused the request as malformed", "bad_request"}},
		{"an answer this version does not know", answersKey, func(s *activationtest.Service) {
			s.Set(func(s *activationtest.Service) {
				s.Answers = map[string]activationtest.Answer{"/connect/v2/activate": refusedPage}
			})
		}, exitcode.Server, []string{"does not know", "403 rate_limited"}},
		{"the service is down", answersKey, func(s *activationtest.Service) { s.Set(func(s *activationtest.Service) { s.Down = true }) },
			exitcode.Server, []string{"Could not reach"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := answersStandIn(t)
			if c.setup != nil {
				c.setup(s)
			}
			dir := answersDataDir(t)
			out, err := runLicenseCmd(t, false, true, dir, c.key)
			requireErr(t, err, c.code, out, c.says...)
			requireAllFiles(t, dir, false)
			if c.key == "short" && len(s.Requests) != 0 {
				t.Fatalf("a malformed key reached the service: %+v", s.Requests)
			}
		})
	}

	t.Run("moves the license here, then says when the transfers are spent", func(t *testing.T) {
		s := answersStandIn(t)
		s.HoldKey(answersKey) // another server holds it
		dir := answersDataDir(t)
		out, err := runLicenseCmd(t, false, false, dir, answersKey)
		requireErr(t, err, exitcode.Usage, out, "(activation_limit)", "--transfer")
		requireAllFiles(t, dir, false)
		for i := 1; i <= 3; i++ {
			if out, err := runLicenseCmd(t, false, true, dir, answersKey); err != nil {
				t.Fatalf("transfer %d: %v\n%s", i, err, out)
			}
			requireAllFiles(t, dir, true)
			s.HoldKey(answersKey) // and another server takes it back
		}
		// The refused transfer changes nothing; the renewal that follows it hears that this server's
		// activation went to the other server, and ends it here as any renewal does.
		out, err = runLicenseCmd(t, false, true, dir, answersKey)
		requireErr(t, err, exitcode.Usage, out, "(transfer_limit)", "refused it (instance_deactivated)")
		if st, ok, _ := activation.ReadRefreshState(dir); !ok || st.State != activation.StateRefused || st.Reason != "instance_deactivated" {
			t.Fatalf("after the renewal that followed the refused transfer: %+v", st)
		}
		if activationFiles(dir)[licenseFileName] {
			t.Fatal("this server keeps a license the service moved to another server")
		}
	})
}

// A person writing a script learns from the help, not from exit 2, that the key is needed.
func TestDeactivateHelpSaysTheKeyIsRequired(t *testing.T) {
	cmd := newDeactivateCmd()
	for _, want := range []string{"activation key", "is required", "--key-file", "standard input"} {
		if !strings.Contains(strings.ReplaceAll(cmd.Long, "\n", " "), want) {
			t.Errorf("deactivate help does not say %q:\n%s", want, cmd.Long)
		}
	}
	if !strings.Contains(cmd.Example, "--key-file") {
		t.Errorf("no example gives the key in a file:\n%s", cmd.Example)
	}
}

// `olivares deactivate`: only the service's release removes the license; a malformed key, a key the
// service refuses, a malformed request, an unknown answer and an unreachable service keep it and say
// which of them happened.
func TestDeactivateSaysWhatTheServiceAnsweredAndKeepsTheLicenseUnlessReleased(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		answer  *activationtest.Answer
		down    bool
		code    int
		says    []string
		noCalls bool
	}{
		{name: "a malformed key", key: "short", code: exitcode.Usage, says: []string{"not an activation key", "keeps its license"}, noCalls: true},
		{name: "a key the service refuses", key: "OAI-NOPE1-NOPE2-NOPE3-NOPE4-NOPE5", code: exitcode.Usage, says: []string{"refused the key (invalid_key", "keeps its license"}},
		{name: "the refresh token instead of the key", key: "ort_" + strings.Repeat("a", 64), code: exitcode.Usage, says: []string{"invalid_key", "refresh tokens cannot deactivate"}},
		{name: "the service judges the request malformed", key: answersKey, answer: &activationtest.Answer{Status: 400, ContentType: "application/json", Body: `{"error":"bad_request","message":"valid activation key is required"}`},
			code: exitcode.Usage, says: []string{"refused the request as malformed", "400 bad_request", "keeps its license"}},
		{name: "an answer this version does not know", key: answersKey, answer: &activationtest.Answer{Status: 429, ContentType: "application/json", Body: `{"error":"rate_limited"}`},
			code: exitcode.Server, says: []string{"does not know", "429 rate_limited", "keeps its license"}},
		{name: "a proxy's page", key: answersKey, answer: &activationtest.Answer{Status: 403, ContentType: "text/html", Body: "<html>denied</html>"},
			code: exitcode.Server, says: []string{"Could not reach"}},
		{name: "the service is down", key: answersKey, down: true, code: exitcode.Server, says: []string{"Could not reach"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			calls := len(s.Requests)
			s.Set(func(s *activationtest.Service) {
				s.Down = c.down
				if c.answer != nil {
					s.Answers = map[string]activationtest.Answer{"/connect/v2/deactivate": *c.answer}
				}
			})
			out, err := runLicenseCmd(t, true, false, dir, c.key)
			requireErr(t, err, c.code, out, c.says...)
			requireAllFiles(t, dir, true)
			if c.noCalls && len(s.Requests) != calls {
				t.Fatalf("a malformed key reached the service: %+v", s.Requests[calls:])
			}
		})
	}

	t.Run("the right key releases the activation and removes the license", func(t *testing.T) {
		answersStandIn(t)
		dir := answersDataDir(t)
		if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
			t.Fatalf("activate: %v\n%s", err, out)
		}
		out, err := runLicenseCmd(t, true, false, dir, answersKey)
		if err != nil || !strings.Contains(out, "Activation released") {
			t.Fatalf("deactivate = %v\n%s", err, out)
		}
		requireAllFiles(t, dir, false)
	})

	t.Run("a server with no activation", func(t *testing.T) {
		answersStandIn(t)
		out, err := runLicenseCmd(t, true, false, answersDataDir(t), answersKey)
		requireErr(t, err, exitcode.NotFound, out, "no active license key activation")
	})
}

// licenseStatusDoc is `olivares license status --data-dir dir -o json`.
func licenseStatusDoc(t *testing.T, dir string) map[string]any {
	t.Helper()
	root := newRootCmd()
	var out strings.Builder
	root.SetOut(&out)
	root.SetArgs([]string{"license", "status", "--data-dir", dir, "-o", "json"})
	if _, err := root.ExecuteC(); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out.String()), &doc); err != nil {
		t.Fatalf("status is not JSON: %v\n%s", err, out.String())
	}
	return doc
}

// An activated server whose renewal meets an answer that is not one of the service's final refusals
// keeps its license and edition, and `license status` says the renewal did not complete and why;
// a final refusal ends the activation, and `license status` says which refusal and what to do.
func TestAnUnclassifiedRefusalKeepsTheLicenseAndAFinalOneEndsIt(t *testing.T) {
	unclassified := []activationtest.Answer{
		{Status: 403, ContentType: "application/json", Body: `{"error":"forbidden","reason":"forbidden","message":"blocked by policy"}`},
		{Status: 403, ContentType: "application/json", Body: `{"reason":"subscription_on_hold"}`},
		{Status: 429, ContentType: "application/json", Body: `{"error":"rate_limited"}`},
		{Status: 403, ContentType: "text/html", Body: "<html>Just a moment</html>"},
		{Status: 503, ContentType: "application/json", Body: `{"error":"upstream_unavailable","message":"ledger unavailable"}`},
	}
	for _, answer := range unclassified {
		t.Run("keeps on "+answer.Body, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			lic, _ := os.ReadFile(filepath.Join(dir, licenseFileName))
			s.Set(func(s *activationtest.Service) {
				s.Answers = map[string]activationtest.Answer{"/connect/v2/refresh": answer}
			})
			res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
			if err == nil || res.Outcome != activation.RefreshOutcomeUnreachable {
				t.Fatalf("RefreshOnce = %+v, %v; want a retry", res, err)
			}
			requireAllFiles(t, dir, true)
			if now, _ := os.ReadFile(filepath.Join(dir, licenseFileName)); !bytes.Equal(now, lic) {
				t.Fatal("the license changed")
			}
			doc := licenseStatusDoc(t, dir)
			ka, _ := doc["key_activation"].(map[string]any)
			msg, _ := ka["message"].(string)
			if doc["status"] != string(license.StatusValid) || ka["state"] != "active" || ka["edition"] != license.EditionBusiness ||
				ka["refresh_failing"] != true || !strings.Contains(msg, "keeps its license") || !strings.Contains(msg, "not a refusal") {
				t.Fatalf("license status = %v", doc)
			}
		})
	}

	for _, code := range []string{"license_inactive", "instance_deactivated", "invalid_credential", "fingerprint_mismatch"} {
		t.Run("ends on "+code, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			s.Set(func(s *activationtest.Service) { s.Refuse = code })
			res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
			if err == nil || res.Outcome != activation.RefreshOutcomeRefused || res.Reason != code {
				t.Fatalf("RefreshOnce = %+v, %v; want refused with %s", res, err, code)
			}
			for name, present := range activationFiles(dir) {
				if present != (name == activation.RefreshStateFile) {
					t.Fatalf("%s present = %v after the final refusal %s", name, present, code)
				}
			}
			doc := licenseStatusDoc(t, dir)
			ka, _ := doc["key_activation"].(map[string]any)
			msg, _ := ka["message"].(string)
			if doc["status"] != "none" || ka["state"] != "stopped" || ka["reason"] != code ||
				!strings.Contains(msg, "("+code+")") || !strings.Contains(msg, activation.RefusalNextStep(code)) {
				t.Fatalf("license status = %v", doc)
			}
		})
	}

	t.Run("a server the license was moved away from hears instance_deactivated", func(t *testing.T) {
		answersStandIn(t)
		here := answersDataDir(t)
		if out, err := runLicenseCmd(t, false, false, here, answersKey); err != nil {
			t.Fatalf("activate: %v\n%s", err, out)
		}
		// Another server (another fingerprint) moves the license to itself with --transfer.
		body := `{"key":"` + answersKey + `","fingerprint":"` + strings.Repeat("c", 64) + `","transfer":true}`
		resp, err := http.Post(os.Getenv(activation.EnvBaseURL)+"/connect/v2/activate", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("transfer from another server = %d", resp.StatusCode)
		}
		res, _ := askingRefresher(here).RefreshOnce(context.Background(), true, 0)
		if res.Outcome != activation.RefreshOutcomeRefused || res.Reason != "instance_deactivated" {
			t.Fatalf("the server the license left: %+v, want refused with instance_deactivated", res)
		}
	})
}
