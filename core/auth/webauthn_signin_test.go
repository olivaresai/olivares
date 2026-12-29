// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/fxamacker/cbor/v2"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// The passkey sign-in at the authenticator: a login like the password's, under
// the same login policy (the network allow-list before anything, require-SSO
// after the proof), and a session that carries the passkey's assurance. The
// assertions are real ES256 signatures over real authenticator data.

var signInRP = auth.WebAuthnRP{ID: "example.com", DisplayName: "Olivares AI", Origins: []string{"https://example.com"}}

type signInKey struct {
	key    *ecdsa.PrivateKey
	id     []byte
	count  uint32
	handle string
}

func (k *signInKey) authData(t *testing.T, attested bool) []byte {
	t.Helper()
	rpHash := sha256.Sum256([]byte(signInRP.ID))
	flags := byte(0x01 | 0x04) // user present, user verified
	if attested {
		flags |= 0x40
	}
	out := append(append([]byte{}, rpHash[:]...), flags)
	k.count++
	out = binary.BigEndian.AppendUint32(out, k.count)
	if attested {
		pub, err := k.key.PublicKey.Bytes() // uncompressed point: 0x04 || X || Y, 32 bytes each
		if err != nil {
			t.Fatal(err)
		}
		cose, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: pub[1:33], -3: pub[33:]})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(k.id)))
		out = append(append(out, k.id...), cose...)
	}
	return out
}

func clientData(t *testing.T, kind, challenge string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": signInRP.Origins[0]})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// optionsOf reads the challenge and, for a creation, the user id of options.
func optionsOf(t *testing.T, options any) (challenge, userID string) {
	t.Helper()
	b, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	return o.PublicKey.Challenge, o.PublicKey.User.ID
}

// passkeyAccount bootstraps an account, signs it in with its password and
// registers a passkey for it.
func passkeyAccount(t *testing.T) (*auth.Authenticator, *signInKey) {
	t.Helper()
	return passkeyAccountOn(t, testStore(t))
}

// passkeyAccountOn is passkeyAccount on st.
func passkeyAccountOn(t *testing.T, st store.Store) (*auth.Authenticator, *signInKey) {
	t.Helper()
	ctx := context.Background()
	a := auth.NewAuthenticator(st, nil)
	if _, err := a.BootstrapSuperadmin(ctx, "root@x.io", "bootstrap-pass-123"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	tok, _, err := a.Login(ctx, "root@x.io", "bootstrap-pass-123", "203.0.113.7")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	p, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	// A first passkey is registered with the password proven in the session.
	if err := a.ConfirmPassword(ctx, p, "bootstrap-pass-123", "203.0.113.7", nil); err != nil {
		t.Fatalf("confirm password: %v", err)
	}
	creation, err := a.BeginWebAuthnRegistration(ctx, p, signInRP)
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	k, reg := newSignInKey(t, "sign-in-test-key", creation)
	if err := a.FinishWebAuthnRegistration(ctx, p, signInRP, reg, "key"); err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	return a, k
}

// newSignInKey makes a passkey, and the browser's answer to registration options.
func newSignInKey(t *testing.T, id string, options any) (*signInKey, []byte) {
	t.Helper()
	challenge, handle := optionsOf(t, options)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := &signInKey{key: key, id: []byte(id), handle: handle}
	att, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	reg, _ := json.Marshal(map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON": b64(clientData(t, "webauthn.create", challenge)), "attestationObject": b64(att),
		},
	})
	return k, reg
}

// assertion is the browser's answer to sign-in options.
func (k *signInKey) assertion(t *testing.T, options any) []byte {
	t.Helper()
	challenge, _ := optionsOf(t, options)
	cd, ad := clientData(t, "webauthn.get", challenge), k.authData(t, false)
	cdHash := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	out, _ := json.Marshal(map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON": b64(cd), "authenticatorData": b64(ad), "signature": b64(sig), "userHandle": k.handle,
		},
	})
	return out
}

func TestPasskeySignInOpensAPasskeySession(t *testing.T) {
	ctx := context.Background()
	a, k := passkeyAccount(t)
	options, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil)
	if err != nil {
		t.Fatalf("begin sign-in: %v", err)
	}
	res, err := a.FinishWebAuthnSignIn(ctx, signInRP, k.assertion(t, options), "203.0.113.7", nil)
	if err != nil {
		t.Fatalf("passkey sign-in: %v", err)
	}
	if res.RequiresMFA() || res.Token == "" {
		t.Fatalf("a passkey sign-in must open a session, not ask a code: %+v", res)
	}
	p, err := a.Authenticate(ctx, res.Token)
	if err != nil {
		t.Fatalf("authenticate the passkey session: %v", err)
	}
	if p.AAL != auth.AAL3 || !slices.Equal(p.AMR, []string{"webauthn"}) {
		t.Fatalf("passkey session aal/amr = %d %v, want 3 [webauthn]", p.AAL, p.AMR)
	}
}

func TestLoginPolicy_NetworkBlocksPasskeySignIn(t *testing.T) {
	ctx := context.Background()
	a, k := passkeyAccount(t)
	options, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil)
	if err != nil {
		t.Fatalf("begin sign-in: %v", err)
	}
	f := &fakeLoginPolicy{networkErr: auth.ErrNetworkNotAllowed}
	a.WithLoginPolicy(f)
	if _, err := a.FinishWebAuthnSignIn(ctx, signInRP, k.assertion(t, options), "203.0.113.7", nil); !errors.Is(err, auth.ErrNetworkNotAllowed) {
		t.Fatalf("passkey sign-in from a blocked network err = %v, want ErrNetworkNotAllowed", err)
	}
	if f.sawSSO != 0 {
		t.Fatalf("RequireSSO consulted %d times on a network-blocked sign-in, want 0", f.sawSSO)
	}
	// And no challenge is handed to a network that may not sign in.
	if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil); !errors.Is(err, auth.ErrNetworkNotAllowed) {
		t.Fatalf("sign-in options for a blocked network err = %v, want ErrNetworkNotAllowed", err)
	}
}

func TestLoginPolicy_RequireSSOBlocksPasskeySignIn(t *testing.T) {
	ctx := context.Background()
	a, k := passkeyAccount(t)
	f := &fakeLoginPolicy{ssoErr: auth.ErrSSORequired}
	a.WithLoginPolicy(f)
	options, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil)
	if err != nil {
		t.Fatalf("begin sign-in: %v", err)
	}
	if _, err := a.FinishWebAuthnSignIn(ctx, signInRP, k.assertion(t, options), "203.0.113.7", nil); !errors.Is(err, auth.ErrSSORequired) {
		t.Fatalf("passkey sign-in under require-SSO err = %v, want ErrSSORequired", err)
	}
	if f.sawSSO != 1 {
		t.Fatalf("RequireSSO consulted %d times, want 1", f.sawSSO)
	}
}

// The sign-in challenges are begun without a session: the store holding them
// is bounded, and past the bound a begin is refused, never grown. The bound is
// reached here by many addresses, each within its own share.
func TestPasskeySignInChallengesAreBounded(t *testing.T) {
	ctx := context.Background()
	a := auth.NewAuthenticator(testStore(t), nil)
	for i := 0; i < 4096; i++ {
		ip := fmt.Sprintf("10.0.%d.%d", i/16, i%16)
		if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, ip, nil); err != nil {
			t.Fatalf("begin %d from %s: %v", i, ip, err)
		}
	}
	if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil); !errors.Is(err, auth.ErrLockedOut) {
		t.Fatalf("a begin past the bound err = %v, want ErrLockedOut", err)
	}
}

// One address that asks for options as fast as it can holds only its own share
// of the pending challenges: it is refused at its share, and a person at another
// address still begins and signs in with their passkey.
func TestPasskeySignInOneAddressCannotTakeEveryChallenge(t *testing.T) {
	ctx := context.Background()
	a, k := passkeyAccount(t)
	flood := 0
	for ; flood < 4096; flood++ {
		_, err := a.BeginWebAuthnSignIn(ctx, signInRP, "198.51.100.66", nil)
		if errors.Is(err, auth.ErrLockedOut) {
			break
		}
		if err != nil {
			t.Fatalf("begin %d from the flooding address: %v", flood, err)
		}
	}
	if flood == 0 || flood >= 4096 {
		t.Fatalf("the flooding address held %d pending challenges before a refusal, want a share well below the engine's 4096", flood)
	}
	options, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil)
	if err != nil {
		t.Fatalf("begin from another address while one address floods: %v", err)
	}
	if _, err := a.FinishWebAuthnSignIn(ctx, signInRP, k.assertion(t, options), "203.0.113.7", nil); err != nil {
		t.Fatalf("passkey sign-in from another address while one address floods: %v", err)
	}
	// A challenge spent gives its place back: the flooding address's share is its
	// pending challenges, not a count of begins.
	if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, "198.51.100.66", nil); !errors.Is(err, auth.ErrLockedOut) {
		t.Fatalf("the flooding address past its share err = %v, want ErrLockedOut", err)
	}
}

// An IPv6 client holds a /64 at least, so its share is its /64's: a client
// rotating through its own prefix gains nothing, and the next /64 is another
// client.
func TestPasskeySignInSharesAnIPv6ClientByItsSlash64(t *testing.T) {
	ctx := context.Background()
	a := auth.NewAuthenticator(testStore(t), nil)
	n := 0
	for ; n < 4096; n++ {
		_, err := a.BeginWebAuthnSignIn(ctx, signInRP, fmt.Sprintf("2001:db8:1:2::%x", n+1), nil)
		if errors.Is(err, auth.ErrLockedOut) {
			break
		}
		if err != nil {
			t.Fatalf("begin %d: %v", n, err)
		}
	}
	if n == 0 || n >= 4096 {
		t.Fatalf("one /64 held %d pending challenges before a refusal, want its one share", n)
	}
	if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, "2001:db8:1:3::1", nil); err != nil {
		t.Fatalf("begin from the next /64: %v", err)
	}
}

// Behind a trusted proxy the share is the client's the proxy attests, as the
// login throttle keys it, not the proxy's own address.
func TestPasskeySignInSharesTheClientBehindATrustedProxy(t *testing.T) {
	ctx := context.Background()
	a := auth.NewAuthenticator(testStore(t), nil)
	trust, err := auth.ParseTrustedLoginProxies("192.0.2.10/32")
	if err != nil {
		t.Fatal(err)
	}
	a.SetTrustedLoginProxies(trust)
	n := 0
	for ; n < 4096; n++ {
		_, err := a.BeginWebAuthnSignIn(ctx, signInRP, "192.0.2.10", []string{"198.51.100.66"})
		if errors.Is(err, auth.ErrLockedOut) {
			break
		}
		if err != nil {
			t.Fatalf("begin %d: %v", n, err)
		}
	}
	if n == 0 || n >= 4096 {
		t.Fatalf("one client behind the proxy held %d pending challenges before a refusal, want its one share", n)
	}
	if _, err := a.BeginWebAuthnSignIn(ctx, signInRP, "192.0.2.10", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("begin from another client behind the same proxy: %v", err)
	}
}
