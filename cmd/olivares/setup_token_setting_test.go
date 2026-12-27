// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// The setup token a deployment chooses (olivaresai/olivares). No failure here prints a token, or an output that
// could hold one: the assertions report booleans.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/webaddr"
)

// platformSetupToken is a token as a deployment platform generates one: 32 random bytes in hexadecimal.
func platformSetupToken(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}

func setupTokenFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "setup-token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// serveWithItsLog runs the engine over dir as a container does, its output and its log in one stream, and returns it.
func serveWithItsLog(t *testing.T, dir string, onServing func(base string)) (string, bindAnnounceResult) {
	t.Helper()
	output, err := os.OpenFile(filepath.Join(t.TempDir(), "container.log"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = output
	defer func() { os.Stderr = stderr }()
	opts := bindAnnounceInsecureOpts(dir, bindAnnounceFreeAddr(t), bindAnnounceFreeAddr(t))
	res := runBindAnnounce(t, opts, output, serveAnnounce(true), onServing)
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(content), res
}

// A platform that generates the setup token shows it to the person who installs. The server takes it from the setting,
// the setup ends with it, and the log names the setting and holds no token. With an account the setting is not read, so
// what a deployment leaves in it never stops a later start.
func TestServeTakesTheSetupTokenOfTheDeployment(t *testing.T) {
	for _, setting := range []string{envSetupToken, envSetupTokenFile} {
		t.Run(setting, func(t *testing.T) {
			token := platformSetupToken(t)
			value := token
			if setting == envSetupTokenFile {
				value = setupTokenFile(t, token+"\n")
			}
			t.Setenv(setting, value)
			dir, status := t.TempDir(), 0
			var postErr error
			log, res := serveWithItsLog(t, dir, func(base string) {
				body, _ := json.Marshal(map[string]string{
					"token": token, "email": "platform@example.test", "password": "a-platform-setup-password-42",
				})
				client, tr := bindAnnounceClient(10 * time.Second)
				defer tr.CloseIdleConnections()
				resp, err := client.Post(base+"/v1/setup", "application/json", bytes.NewReader(body))
				if err != nil {
					postErr = err
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				status = resp.StatusCode
			})
			if res.err != nil || postErr != nil || status != http.StatusCreated {
				t.Fatalf("setup with the deployment's token answered %d (request: %v, engine: %v), want 201", status, postErr, res.err)
			}
			if strings.Contains(log, token) || bindAnnounceTokenRE.MatchString(log) {
				t.Error("the log holds a setup token (content withheld)")
			}
			if panel, named := strings.Contains(log, "FIRST-BOOT SETUP"), strings.Contains(log, setting+"\n"); !panel || !named {
				t.Errorf("the log shows the setup panel: %t, and names %s in it: %t; want both", panel, setting, named)
			}

			t.Setenv(setting, "changeme")
			if _, again := serveWithItsLog(t, dir, nil); again.err != nil || !again.answered {
				t.Errorf("with an account, the next start read the setting: answered=%t err=%v", again.answered, again.err)
			}
		})
	}
}

// A token this server cannot use refuses the start with the exit code of a configuration only an operator can change,
// names the setting and what to put in it, and never repeats the value.
func TestAnUnusableSetupTokenRefusesTheStart(t *testing.T) {
	eng := newAnnounceTestEngine(t)
	token, repeated := platformSetupToken(t), strings.Repeat("olivares", 5)
	absent := filepath.Join(t.TempDir(), "absent")
	for _, tc := range []struct {
		name string
		env  map[string]string
		says []string
	}{
		{"a placeholder", map[string]string{envSetupToken: "changeme"}, []string{envSetupToken + ": ", "shorter than 32 characters", "openssl rand -hex 32"}},
		{"a word repeated, in a file", map[string]string{envSetupTokenFile: setupTokenFile(t, repeated)}, []string{envSetupTokenFile + ": ", "repeats itself"}},
		{"an empty file", map[string]string{envSetupTokenFile: setupTokenFile(t, "\n")}, []string{envSetupTokenFile + ": ", "shorter than 32 characters"}},
		{"no file at the path", map[string]string{envSetupTokenFile: absent}, []string{envSetupTokenFile, absent}},
		{"a directory at the path", map[string]string{envSetupTokenFile: t.TempDir()}, []string{envSetupTokenFile, "not a regular file"}},
		{"both settings", map[string]string{envSetupToken: token, envSetupTokenFile: setupTokenFile(t, token)}, []string{envSetupToken + " and " + envSetupTokenFile, "one of them"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setting, err := useChosenSetupToken(context.Background(), eng, envOf(tc.env))
			if err == nil || setting != "" || exitcode.From(err) != exitcode.Refused {
				t.Fatalf("setting %q, exit %d, want a refusal with exit %d: %v", setting, exitcode.From(err), exitcode.Refused, err)
			}
			for _, want := range tc.says {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q", want)
				}
			}
			for _, value := range []string{token, "changeme", repeated} {
				if strings.Contains(err.Error(), value) {
					t.Error("the refusal repeats the value (withheld)")
				}
			}
			if bindAnnounceTokenExists(t, eng.dataDir) {
				t.Error("a refused token left setup.token behind")
			}
		})
	}

	t.Setenv(envSetupToken, "changeme")
	dataDir, out := t.TempDir(), &bindAnnounceBuffer{}
	res := runBindAnnounce(t, bindAnnounceInsecureOpts(dataDir, bindAnnounceFreeAddr(t), bindAnnounceFreeAddr(t)), out, serveAnnounce(true), nil)
	if exitcode.From(res.err) != exitcode.Refused {
		t.Errorf("serve ended with exit %d, want %d: %v", exitcode.From(res.err), exitcode.Refused, res.err)
	}
	requireNoAnnouncementEffects(t, "a setup token that can be guessed", res, out, dataDir)
}

// A person can set the token after a first start printed one they cannot read: it takes the place of the minted one
// while no account exists. An empty setting, as a Compose file passes one that is not set, changes nothing.
func TestTheSetupTokenOfTheDeploymentReplacesAMintedOne(t *testing.T) {
	eng := bootPendingSetup(t)
	minted, err := os.ReadFile(bindAnnounceTokenFile(eng.dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if setting, err := useChosenSetupToken(context.Background(), eng, envOf(map[string]string{envSetupToken: "", envSetupTokenFile: " "})); setting != "" || err != nil {
		t.Fatalf("empty settings answered %q, %v", setting, err)
	}
	if kept, err := os.ReadFile(bindAnnounceTokenFile(eng.dataDir)); err != nil || !bytes.Equal(kept, minted) {
		t.Fatalf("empty settings changed the token in force (err %v)", err)
	}
	token := platformSetupToken(t)
	setting, err := useChosenSetupToken(context.Background(), eng, envOf(map[string]string{envSetupToken: " " + token + "\n"}))
	if err != nil || setting != envSetupToken {
		t.Fatalf("setting %q, err %v, want %s in force", setting, err, envSetupToken)
	}
	if !eng.setupTok.Verify(token) {
		t.Error("the deployment's token is not the one in force")
	}
}

// Whatever tells a person where the setup token is names the setting of the deployment, and sends nobody to a log that
// does not hold it.
func TestEveryPlaceThatAsksForTheSetupTokenNamesTheSetting(t *testing.T) {
	eng := newAnnounceTestEngine(t)
	addr := resolveConsoleAddress(webaddr.Address{}, ":8443", false)
	addr.Container, addr.SetupTokenFrom = true, envSetupToken
	addr = addr.withPlan(webAuthnPlan{Source: "per-request"})
	dir := t.TempDir()
	if err := writeConsoleState(dir, newConsoleState(addr, ":8443", ":8444", false)); err != nil {
		t.Fatal(err)
	}
	if err := secure.NewSetupToken(filepath.Join(dir, "setup.token")).Choose(platformSetupToken(t)); err != nil {
		t.Fatal(err)
	}
	for name, say := range map[string]func(io.Writer) error{
		"serve":       func(w io.Writer) error { return announceSetup(context.Background(), w, eng, addr, false) },
		"quickstart":  func(w io.Writer) error { return announceQuickstart(context.Background(), w, eng, addr) },
		"first-boot":  func(w io.Writer) error { return runFirstBoot(w, dir, false) },
		"replacement": func(w io.Writer) error { return runFirstBoot(w, dir, true) },
	} {
		var out bytes.Buffer
		if err := say(&out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(out.String(), envSetupToken) {
			t.Errorf("%s does not name %s", name, envSetupToken)
		}
		if strings.Contains(out.String(), "docker logs") {
			t.Errorf("%s sends the reader to a log that holds no token", name)
		}
		if name != "replacement" && (bindAnnounceTokenRE.MatchString(out.String()) || strings.Contains(out.String(), "cannot be shown again")) {
			t.Errorf("%s speaks of a token the server made", name)
		}
	}
	if bindAnnounceTokenExists(t, eng.dataDir) {
		t.Error("a panel that names the deployment's token minted another one")
	}
}
