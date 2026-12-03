// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
)

// The published test vectors of "Unix crypt using SHA-256 and SHA-512" (Drepper), the algorithm
// glibc and libxcrypt verify for a $6$ password field. They hash sample strings, not passwords.
func TestSHA512CryptMatchesThePublishedVectors(t *testing.T) {
	for _, v := range []struct {
		key, salt string
		rounds    int
		hash      string
	}{
		{"Hello world!", "saltstring", 5000,
			"svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"Hello world!", "saltstringsaltstring", 10000,
			"OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
	} {
		got := sha512Crypt([]byte(v.key), []byte(v.salt), v.rounds)
		if i := strings.LastIndexByte(got, '$'); got[i+1:] != v.hash {
			t.Errorf("sha512Crypt(%q, %q, %d) = %s, want hash %s", v.key, v.salt, v.rounds, got, v.hash)
		}
	}
}

// The engine hashes the password before anything leaves it: the hash is the shape the helper admits,
// verifies against the password, carries a fresh salt each time and does not contain the password.
func TestHashHostPasswordIsAFreshSaltedSHA512CryptHash(t *testing.T) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	password := "pw-" + hex.EncodeToString(raw)
	first, err := HashHostPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashHostPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidHostPasswordHash(first) || !strings.HasPrefix(first, "$6$rounds=100000$") {
		t.Fatalf("hash %q is not the SHA-512 crypt shape the helper admits", first)
	}
	if strings.Contains(first, password) {
		t.Fatal("the hash carries the password")
	}
	if first == second {
		t.Fatal("two hashes of one password share their salt")
	}
	if !VerifyHostPassword(password, first) || VerifyHostPassword(password+"x", first) {
		t.Fatal("the hash does not verify the password, or verifies another")
	}
}

func TestValidHostPasswordHashAdmitsOnlyTheEnginesShape(t *testing.T) {
	salt := strings.Repeat("a", 16)
	body := strings.Repeat("b", 86)
	for _, refused := range []string{
		"", "!", "*", "!!", "plaintext-password",
		"$6$" + salt + "$" + body,                      // implicit rounds
		"$6$rounds=1000$" + salt + "$" + body,          // below the default cost
		"$6$rounds=100000$" + salt[:8] + "$" + body,    // short salt
		"$6$rounds=100000$" + salt + "$" + body[:85],   // short hash
		"$y$j9T$" + salt + "$" + body,                  // another method
		"$6$rounds=100000$" + salt + "$" + body + "\n", // a second chpasswd line
		"$6$rounds=100000$" + salt + "$" + body + ":0", // a field separator
	} {
		if ValidHostPasswordHash(refused) {
			t.Errorf("ValidHostPasswordHash(%q) = true", refused)
		}
	}
	if !ValidHostPasswordHash("$6$rounds=100000$" + salt + "$" + body) {
		t.Error("the engine's shape is refused")
	}
}

func TestValidHostAccountNameRefusesSystemAndMalformedNames(t *testing.T) {
	for _, name := range []string{"ana", "j_doe", "ops-1", "_svc"} {
		if err := ValidHostAccountName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{
		"", "root", "wheel", "nobody", "sshd", "admin", "olivares", "olivares-admin", "systemd-network",
		"cockpit-ws", "Ana", "1ana", "-ana", "ana:x", "ana\n", "ana$", "../ana", "ana b",
		strings.Repeat("a", 33),
	} {
		if err := ValidHostAccountName(name); err == nil {
			t.Errorf("%q was admitted", name)
		}
	}
}

func TestValidHostPasswordEnforcesThePolicy(t *testing.T) {
	ok := strings.Repeat("k", HostPasswordMinLen)
	if err := ValidHostPassword(ok, "ana"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		strings.Repeat("k", HostPasswordMinLen-1),
		strings.Repeat("k", HostPasswordMaxLen+1),
		ok + "\x00", ok + "\n", "\xff" + ok,
		"anaanaanaana",
	} {
		if err := ValidHostPassword(p, "anaanaanaana"); err == nil {
			t.Errorf("password %q was admitted", p)
		}
	}
}
