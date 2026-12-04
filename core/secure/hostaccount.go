// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The host administrator a seedless appliance's first run creates: the engine checks the
// account name and the password and hashes the password; the appliance's one-shot root helper checks
// the name and the hash again and applies them with useradd and chpasswd -e. Both sides use these
// functions, so the rules have one source.

// The hand-over between the engine and the helper. The engine (the product account) writes the
// request into the spool directory, which olivares.service's drop-in makes and owns; the request's
// appearance starts the helper (olivares-host-admin.path), which reads and removes it, and after it
// has created the account writes the closing marker, after which neither its units nor the engine's
// route run again.
const (
	HostAdminSpoolDir     = "/run/olivares-host-admin"
	HostAdminRequestFile  = "request"
	HostAdminClosedMarker = "/etc/olivares-appliance/host-admin.closed"
)

// HostPasswordMinLen and HostPasswordMaxLen bound the host administrator's password. The account
// can become root with sudo, so the floor is higher than the product's (auth.MinPasswordLen); the
// ceiling bounds the hash's work, which grows with the password's length.
const (
	HostPasswordMinLen = 12
	HostPasswordMaxLen = 256
)

// HostPasswordRounds is the SHA-512 crypt cost of the host administrator's password, twenty times
// the default 5000 that /etc/login.defs implies when SHA_CRYPT_MIN_ROUNDS is unset.
const HostPasswordRounds = 100000

var (
	// ErrHostAccountName refuses an account name the host administrator cannot take.
	ErrHostAccountName = errors.New("secure: the account name must be 1 to 32 characters of a-z, 0-9, _ and -, start with a letter or _, and not be a system account's name")
	// ErrHostPassword refuses a password the host administrator cannot have.
	ErrHostPassword = errors.New("secure: the password must be 12 to 256 bytes of printable text and differ from the account name")
)

var hostAccountName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// reservedHostAccounts are names of the accounts and groups AlmaLinux 10 and the appliance's own
// packages create, and names that read as an authority. The helper also refuses any name already in
// /etc/passwd or /etc/group, which covers every system account this list does not name.
var reservedHostAccounts = map[string]bool{
	"root": true, "bin": true, "daemon": true, "adm": true, "lp": true, "sync": true, "shutdown": true,
	"halt": true, "mail": true, "operator": true, "games": true, "ftp": true, "nobody": true, "wheel": true,
	"sudo": true, "admin": true, "administrator": true, "dbus": true, "polkitd": true, "sshd": true,
	"chrony": true, "tss": true, "unbound": true, "rpc": true, "rpcuser": true, "setroubleshoot": true,
	"sssd": true, "clevis": true, "dnsmasq": true, "docker": true, "containerd": true, "systemd": true,
	"users": true, "utmp": true, "tty": true, "disk": true, "kmem": true, "input": true, "kvm": true,
	"render": true, "video": true, "audio": true, "cdrom": true, "dialout": true, "floppy": true,
	"tape": true, "lock": true, "man": true, "mem": true, "ssh_keys": true, "sgx": true,
}

// reservedHostPrefixes are prefixes of the appliance's and the base system's own accounts.
var reservedHostPrefixes = []string{"olivares", "systemd-", "cockpit", "nfs", "gnome-", "pcp"}

// ValidHostAccountName reports ErrHostAccountName for a name the host administrator cannot take.
func ValidHostAccountName(name string) error {
	if !hostAccountName.MatchString(name) || reservedHostAccounts[name] {
		return ErrHostAccountName
	}
	for _, prefix := range reservedHostPrefixes {
		if strings.HasPrefix(name, prefix) {
			return ErrHostAccountName
		}
	}
	return nil
}

// ValidHostPassword reports ErrHostPassword for a password the host administrator cannot have:
// shorter than HostPasswordMinLen or longer than HostPasswordMaxLen bytes, not UTF-8, holding a
// control character (crypt(3) stops at a NUL), or the account's own name.
func ValidHostPassword(password, account string) error {
	if len(password) < HostPasswordMinLen || len(password) > HostPasswordMaxLen || !utf8.ValidString(password) ||
		strings.ContainsFunc(password, unicode.IsControl) || strings.EqualFold(password, account) {
		return ErrHostPassword
	}
	return nil
}

// HashHostPassword returns the SHA-512 crypt hash ("$6$rounds=…$salt$hash", the glibc and libxcrypt
// format AlmaLinux 10's PAM verifies) of password with a fresh random salt, for chpasswd -e. The
// plaintext never leaves the caller.
func HashHostPassword(password string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	salt := make([]byte, len(raw))
	for i, b := range raw {
		salt[i] = cryptAlphabet[int(b)%len(cryptAlphabet)]
	}
	return sha512Crypt([]byte(password), salt, HostPasswordRounds), nil
}

// hostPasswordHash is the one hash shape HashHostPassword produces.
var hostPasswordHash = regexp.MustCompile(`^\$6\$rounds=([1-9][0-9]{3,8})\$[./0-9A-Za-z]{16}\$[./0-9A-Za-z]{86}$`)

// ValidHostPasswordHash reports whether hash has the shape HashHostPassword produces: SHA-512 crypt,
// explicit rounds of at least 5000, a 16-character salt. The helper refuses anything else, so it
// never writes a locked, empty or plaintext password field.
func ValidHostPasswordHash(hash string) bool {
	m := hostPasswordHash.FindStringSubmatch(hash)
	if m == nil {
		return false
	}
	rounds, err := strconv.Atoi(m[1])
	return err == nil && rounds >= 5000
}

// VerifyHostPassword reports whether password matches a hash ValidHostPasswordHash accepts.
func VerifyHostPassword(password, hash string) bool {
	m := hostPasswordHash.FindStringSubmatch(hash)
	if m == nil {
		return false
	}
	rounds, err := strconv.Atoi(m[1])
	if err != nil {
		return false
	}
	salt := strings.SplitN(hash, "$", 5)[3]
	return sha512Crypt([]byte(password), []byte(salt), rounds) == hash
}

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// sha512Crypt is Ulrich Drepper's SHA-512 crypt ("Unix crypt using SHA-256 and SHA-512", the
// algorithm glibc and libxcrypt implement as $6$), with the rounds always written out. salt is at
// most 16 characters of cryptAlphabet.
func sha512Crypt(password, salt []byte, rounds int) string {
	if len(salt) > 16 {
		salt = salt[:16]
	}
	// B: password, salt, password.
	b := sha512.New()
	b.Write(password)
	b.Write(salt)
	b.Write(password)
	sumB := b.Sum(nil)

	// A: password, salt, then B for each byte of the password, then B or the password for each bit
	// of its length.
	a := sha512.New()
	a.Write(password)
	a.Write(salt)
	n := len(password)
	for ; n > 64; n -= 64 {
		a.Write(sumB)
	}
	a.Write(sumB[:n])
	for n = len(password); n > 0; n >>= 1 {
		if n&1 != 0 {
			a.Write(sumB)
		} else {
			a.Write(password)
		}
	}
	sumA := a.Sum(nil)

	// P: the hash of the password repeated once per byte, stretched to the password's length.
	dp := sha512.New()
	for range password {
		dp.Write(password)
	}
	sumDP := dp.Sum(nil)
	p := make([]byte, 0, len(password))
	for n = len(password); n >= 64; n -= 64 {
		p = append(p, sumDP...)
	}
	p = append(p, sumDP[:n]...)

	// S: the hash of the salt repeated 16 + A[0] times, cut to the salt's length.
	ds := sha512.New()
	for i := 0; i < 16+int(sumA[0]); i++ {
		ds.Write(salt)
	}
	s := ds.Sum(nil)[:len(salt)]

	c := sumA
	for i := 0; i < rounds; i++ {
		h := sha512.New()
		if i&1 != 0 {
			h.Write(p)
		} else {
			h.Write(c)
		}
		if i%3 != 0 {
			h.Write(s)
		}
		if i%7 != 0 {
			h.Write(p)
		}
		if i&1 != 0 {
			h.Write(c)
		} else {
			h.Write(p)
		}
		c = h.Sum(nil)
	}

	var out strings.Builder
	out.WriteString("$6$rounds=" + strconv.Itoa(rounds) + "$")
	out.Write(salt)
	out.WriteByte('$')
	encode := func(b2, b1, b0 byte, chars int) {
		w := uint(b2)<<16 | uint(b1)<<8 | uint(b0)
		for ; chars > 0; chars-- {
			out.WriteByte(cryptAlphabet[w&0x3f])
			w >>= 6
		}
	}
	order := [...][3]int{
		{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4}, {47, 5, 26}, {6, 27, 48},
		{28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32}, {12, 33, 54}, {34, 55, 13},
		{56, 14, 35}, {15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41},
	}
	for _, o := range order {
		encode(c[o[0]], c[o[1]], c[o[2]], 4)
	}
	encode(0, 0, c[63], 2)
	return out.String()
}
