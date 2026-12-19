// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"slices"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// THE ORGANIZATION'S PROVIDER KEY STAYS IN THE SERVER.
// A session on a key from Providers holds a token of its own, minted for that
// launch, in the variable its tool reads the key from (mintFromProviderRecord). The key
// stays in the engine's memory: the session proxy, which runs in the engine, holds it for
// the life of the launch and puts it in place of the token on the record's own endpoint,
// after the TLS name and the decrypted request named that endpoint (egress.Policy.
// ProviderKey). Copied out by hand, the token gets no answer: the provider does not know
// it, another session's proxy refuses it, and no proxy holds it after the launch ends.

// heldKeyPairs are the official tools whose sessions on a key from Providers run on a
// session token, with the kinds of key each binds. Each tool's key sessions already ran
// behind the session proxy (driverfacts EgressMeasured), so the token closes no
// destination that was open before; for each pair a test and a real turn on a build prove
// the replacement. Any other pair refuses the launch (heldKeyRefusal). Grok Build is not
// here: its key sessions keep the server's network, with no session proxy in their path.
var heldKeyPairs = map[string][]string{
	providerDriverClaude:      {ProviderKindAnthropic},
	providerDriverCodex:       {ProviderKindOpenAI, ProviderKindOpenAICompatible},
	providerDriverGemini:      {ProviderKindGemini},
	providerDriverAntigravity: {ProviderKindGemini},
	providerDriverOpenCode:    {ProviderKindAnthropic, ProviderKindOpenAI, ProviderKindXAI, ProviderKindOpenAICompatible},
	"qwen-code":               {ProviderKindOpenAI, ProviderKindOpenAICompatible},
	"mistral-vibe":            {ProviderKindOpenAICompatible},
	"kimi-code":               {ProviderKindAnthropic, ProviderKindOpenAICompatible},
	"glm-agent":               {ProviderKindAnthropic, ProviderKindOpenAICompatible},
}

// heldKeyRefusal is the sentence for a tool, or a kind of key, the session proxy cannot put
// the key in place of a token for: one cause each, and a next step. It never falls back to
// the key in the environment.
func heldKeyRefusal(driver, kind string) error {
	facts, _ := driverfacts.Lookup(driver)
	if facts.EgressMeasured && slices.Contains(heldKeyPairs[driver], kind) {
		return nil
	}
	name := facts.Name
	if name == "" {
		name = driver
	}
	if !facts.EgressMeasured {
		// Its sessions keep the server's network: no request of theirs passes the server,
		// where the key is added.
		return &runErr{http.StatusConflict, name + " cannot run on a key from Providers. The key stays in the server, and " + name +
			"'s requests do not go through the server. Use " + name + "'s own sign-in, or another tool on this key."}
	}
	// Its requests go through the server, but this kind of key was not proved with it.
	return &runErr{http.StatusConflict, name + " is not yet proved with " + kind + " keys that stay in the server, so it does not start on one. Use " +
		name + "'s own sign-in, or another tool on this key."}
}

// errHeldKeyOnAnotherNode refuses a launch on another node with a key from Providers: that
// node's proxy would have to hold the key, and the key stays in this server.
var errHeldKeyOnAnotherNode = &runErr{http.StatusConflict,
	"a session on another node cannot run on a key from Providers, because the key stays in this server. Start the session on this server"}

// providerKeyRedactName and providerKeyMark withhold a session token, and the key it stands
// for, from the run's output: "[secret provider key]".
const (
	providerKeyRedactName = "\x00provider_key"
	providerKeyMark       = "provider key"
)

// sessionTokenPrefix tells whoever finds a session token that it is not a provider key.
const sessionTokenPrefix = "olivares-session-"

// providerSessionToken is a new random token for one launch. It is not derived from the
// key and says nothing about it.
func providerSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return sessionTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// heldKeyLaunchRefusal is the last look before a child exists: a launch whose credential
// holds a provider key starts only with a session proxy that holds that key for the
// token its child carries, on this server. Anything else refuses; it is a guard, as
// mintLaunchAuthority and childSpec already arrange both.
func heldKeyLaunchRefusal(cred Credential, spec LaunchSpec) error {
	if len(cred.heldKey) == 0 {
		return nil
	}
	if spec.RunOn != "" {
		return errHeldKeyOnAnotherNode
	}
	if p := spec.NetworkPolicy; p == nil || len(p.ProviderKey) == 0 || p.CredentialSHA256 != sha256.Sum256([]byte(cred.sessionToken)) {
		return &runErr{http.StatusServiceUnavailable,
			"the server could not prepare the connection that adds the provider key to this session's requests, so the session did not start. Start the session again; if this repeats, tell your administrator"}
	}
	return nil
}

// withoutHeldKey is a session's network policy for a process that is not the session's
// tool and holds no token (its folder's setup command, a sandbox check): the same
// destinations, no key for its proxy to hold, and no granted secret for it to add.
func withoutHeldKey(p *egress.Policy) *egress.Policy {
	if p == nil || len(p.ProviderKey) == 0 && len(p.Secrets) == 0 && p.OnResponseHeaders == nil && p.ContentInspector == nil && p.ResponseInspector == nil {
		return p
	}
	c := *p
	c.ProviderKey, c.Secrets, c.OnResponseHeaders, c.ContentInspector, c.ResponseInspector = nil, nil, nil, nil, nil
	return &c
}
