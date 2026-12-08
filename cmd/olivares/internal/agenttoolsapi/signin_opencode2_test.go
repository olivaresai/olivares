// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubOpenCode2 answers as OpenCode 2 does (measured on 2.2.0 and 2.4.5): --version prints
// "opencode v2.4.5"; `auth login <integration> --method <id>` prints "Enter code:" before
// its link and stores the login in auth.json; `auth list --format json` prints the
// integrations that hold a credential there ([] for an empty file). Every form of OpenCode 1 is refused, as 2.x refuses
// it, and a read or login without --standalone fails the test: without it OpenCode 2
// starts a background service and leaves it running.
const stubOpenCode2 = `#!/bin/sh
[ "$1" = "--version" ] && { echo 'opencode v2.4.5'; exit 0; }
case " $* " in *" --standalone "*) ;; *) echo "no --standalone: $*" >&2; exit 9;; esac
f="$XDG_DATA_HOME/opencode/auth.json"
case "$1 $2 $3 $4 $5" in
"auth login openai --method chatgpt-headless")
  printf '┌  Connect an integration\n│\n◇  Authorization started\n│\n●  Enter code: WXYZ-98765\n│\n●  https://auth.openai.com/codex/device\n│\n◇  Waiting for authorization...\n'
  sleep 1; mkdir -p "$XDG_DATA_HOME/opencode"
  echo '{"openai":{"type":"oauth","refresh":"fixture","access":"fixture","expires":0}}' > "$f"
  echo '└  Connected'; exit 0;;
"auth login opencode --method device")
  printf '┌  Connect an integration\n│\n●  Enter code: KLMN-PQRS\n│\n●  https://opencode.ai/console/device?user_code=KLMN-PQRS&client_id=opencode-cli\n│\n◇  Waiting for authorization...\n'
  sleep 1; mkdir -p "$XDG_DATA_HOME/opencode"
  echo '{"opencode":{"type":"api","key":"fixture"}}' > "$f"
  echo '└  Connected'; exit 0;;
"auth list --standalone --format json")
  sep=''; printf '['
  if grep -q '"openai"' "$f" 2>/dev/null; then printf '{"id":"openai","name":"OpenAI","connections":[{"type":"credential","id":"cred_1","label":"OAuth","method":"oauth"}]}'; sep=,; fi
  if grep -q '"opencode"' "$f" 2>/dev/null; then printf '%s{"id":"opencode","name":"OpenCode","connections":[{"type":"credential","id":"cred_2","label":"API key","method":"key"}]}' "$sep"; fi
  printf ']\n'; exit 0;;
esac
echo "Unrecognized command: $*" >&2; exit 1
`

func withOpenCode2(t *testing.T) func(*Module, string) {
	return func(_ *Module, bin string) {
		if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(stubOpenCode2), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// OpenCode 2's sign-in through the engine: its status is read from auth list's JSON with
// --standalone, its ChatGPT login shows the code it prints before its link, and its own
// account signs in by its device link. Neither key method is offered: both read the key
// from a terminal, which a relayed login does not have.
func TestOpenCode2SignInUsesItsOwnForms(t *testing.T) {
	call, home := newSignInServer(t, withOpenCode2(t))
	statusPath := "/v1/m/agenttools/sign-in?driver=opencode"
	code, st := call("GET", statusPath, nil)
	if code != 200 || st["installed"] != true || st["signed_in"] != false {
		t.Fatalf("fresh status = %d %v, want installed and not signed in", code, st)
	}
	var ids []string
	for _, m := range st["methods"].([]any) {
		ids = append(ids, m.(map[string]any)["id"].(string))
	}
	if strings.Join(ids, ",") != "opencode,chatgpt-headless" {
		t.Fatalf("methods %v, want OpenCode 2's device logins", st["methods"])
	}
	if code, out := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "opencode", "method": "opencode-go"}); code != 400 ||
		!strings.Contains(out["error"].(map[string]any)["message"].(string), "opencode, chatgpt-headless") {
		t.Fatalf("the Go key method = %d %v, want refused with the methods offered", code, out)
	}
	code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "opencode", "account_ref": "ppf_chatgpt"})
	if code != 202 || flow["state"] != "waiting" || flow["url"] != "https://auth.openai.com/codex/device" || flow["user_code"] != "WXYZ-98765" {
		t.Fatalf("ChatGPT start = %d %v, want its link and the code printed before it", code, flow)
	}
	pollSignIn(t, call, flow["id"].(string), "signed_in")
	if code, st := call("GET", statusPath+"&account_ref=ppf_chatgpt", nil); code != 200 || st["signed_in"] != true || st["method"] != "ChatGPT" {
		t.Fatalf("ChatGPT account status = %d %v", code, st)
	}
	code, flow = call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "opencode", "account_ref": "ppf_zen", "method": "opencode"})
	if code != 202 || flow["state"] != "waiting" || !strings.HasPrefix(flow["url"].(string), "https://opencode.ai/console/device?") || flow["user_code"] != "KLMN-PQRS" {
		t.Fatalf("OpenCode start = %d %v, want its device link and code", code, flow)
	}
	pollSignIn(t, call, flow["id"].(string), "signed_in")
	if code, st := call("GET", statusPath+"&account_ref=ppf_zen", nil); code != 200 || st["signed_in"] != true || st["method"] != "OpenCode Zen" {
		t.Fatalf("OpenCode account status = %d %v", code, st)
	}
	if _, err := os.Stat(filepath.Join(home, "opencode", "ppf_zen", ".local", "share", "opencode", "auth.json")); err != nil {
		t.Fatalf("OpenCode 2 did not store its login in the account's home: %v", err)
	}
}

// auth list --format json of OpenCode 2 (2.2.0, 2.4.5): a login counts only when its own
// integration lists a connection; an OpenAI API key is a key, not the ChatGPT login; an
// answer that is not the array is not recognized, never "signed out".
func TestOpenCode2SignInStatusReadsTheIntegrations(t *testing.T) {
	for _, tc := range []struct {
		name, raw    string
		signedIn     bool
		method       string
		unrecognized bool
	}{
		{"none", "[]\n", false, "", false},
		{"all", `[{"id":"opencode-go","connections":[{"method":"key"}]},{"id":"anthropic","connections":[{"method":"key"}]},{"id":"openai","connections":[{"method":"oauth"}]},{"id":"opencode","connections":[{"method":"key"}]}]`, true, "OpenCode Zen, OpenCode Go, ChatGPT", false},
		{"openai key", `[{"id":"openai","connections":[{"method":"key"}]}]`, false, "", false},
		{"other provider", `[{"id":"anthropic","connections":[{"method":"oauth"}]}]`, false, "", false},
		{"no connection", `[{"id":"opencode","connections":[]}]`, false, "", false},
		{"table", "OpenCode     API key     stored\n", false, "", true},
		{"null", "null", false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := openCode2SignInStatus(SignInStatus{Driver: "opencode"}, []byte(tc.raw))
			if st.SignedIn != tc.signedIn || st.Method != tc.method || st.unrecognized != tc.unrecognized {
				t.Fatalf("status %+v (unrecognized %v), want signed in %v method %q unrecognized %v", st, st.unrecognized, tc.signedIn, tc.method, tc.unrecognized)
			}
		})
	}
}
