// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// A SESSION'S HELPER SOCKETS SERVE ONLY THAT SESSION (CS-02).
//
// Every session's proxy socket and preview relay socket is a socket at a path, and every
// session and terminal runs as the engine's one user. Landlock does not govern connect(2)
// to a socket at a path, the kernel lists every bound path in /proc/net/unix, and the
// sockets' mode cannot tell one session of that user from another. So a confined child of
// another person, on the host's network (a terminal opened on a folder, a tool with no
// egress policy), could connect to them: use this session's proxy, with its destinations,
// and reach through its preview relay every loopback port inside its network namespace.
//
// Each proxy therefore has a key of its own, and every connection to its socket starts with
// the key and a newline; every connection to the preview relay starts the same way. A
// connection that does not is closed before a byte of it is served. The key never travels in
// argv or the environment, and it is never in the engine's temporary directory, where a
// folder or a home granted at or above it would hand it to another session:
//
//   - The session's own network helper on this host gets it on a pipe it inherits (KeyFD),
//     read before any confinement applies and closed before the tool starts.
//   - The engine keeps it in memory, for its own connections to the preview relay
//     (previewKeys, DialPreview).
//   - A container's relay runs under the container runtime, not as a child of the engine: it
//     reads the key from a file only the engine's user may read, which the caller places
//     where no other session is granted (Policy.KeyFile: the run's own directory under the
//     data directory) and mounts into the container read-only.

// sessionKeyName is the file, in a proxy's directory, that holds the proxy's key.
const sessionKeyName = "key"

// sessionKeyLength is the length of a key: 32 random bytes in hexadecimal.
const sessionKeyLength = 64

// NewKey makes a key: 32 random bytes in hexadecimal, held in memory until a caller writes it
// where it chooses (WriteKeyFile).
func NewKey() (string, error) { return newKey() }

// newKey makes a key: 32 random bytes in hexadecimal.
func newKey() (string, error) {
	raw := make([]byte, sessionKeyLength/2)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// WriteKeyFile writes key at path, a file that must not exist yet, which only the engine's user
// may read. The caller chooses a place no other session is granted (the run's own directory).
func WriteKeyFile(path, key string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, key); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

// ReadKeyFile reads the key WriteKeyFile wrote at path.
func ReadKeyFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(raw) != sessionKeyLength {
		return "", errors.New("the session's relay key is malformed")
	}
	return string(raw), nil
}

// NewSessionKey makes a key and writes it in dir, a directory the caller has just made, as
// sessionKeyName: the place of a key whose caller names no other (a launch with no run
// directory, a test).
func NewSessionKey(dir string) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	return key, WriteKeyFile(filepath.Join(dir, sessionKeyName), key)
}

// ReadSessionKey reads the key NewSessionKey wrote in dir.
func ReadSessionKey(dir string) (string, error) {
	return ReadKeyFile(filepath.Join(dir, sessionKeyName))
}

// readKeyFD reads the key a helper inherits on descriptor fd (KeyFD), and closes it, so the tool
// started after it never holds it.
func readKeyFD(fd int) (string, error) {
	if fd < 3 {
		return "", errors.New("the session's relay key was not handed to its network helper")
	}
	f := os.NewFile(uintptr(fd), "session-relay-key")
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, sessionKeyLength+1))
	if err != nil {
		return "", err
	}
	if len(raw) != sessionKeyLength {
		return "", errors.New("the session's relay key is malformed")
	}
	return string(raw), nil
}

// previewKeys are the keys of the preview relays this engine started, by socket path, for
// DialPreview. An entry goes with its relay (Wrap's release).
var previewKeys sync.Map

// PresentsKey reads the first bytes of a connection and reports whether they are key and a
// newline. It reads exactly that many bytes, so nothing after them is consumed. An empty key
// admits nobody.
func PresentsKey(r io.Reader, key string) bool {
	if len(key) != sessionKeyLength {
		return false
	}
	buf := make([]byte, len(key)+1)
	if _, err := io.ReadFull(r, buf); err != nil {
		return false
	}
	return buf[len(key)] == '\n' && subtle.ConstantTimeCompare(buf[:len(key)], []byte(key)) == 1
}

// dialSessionProxy connects to a session's proxy socket and presents its key.
func dialSessionProxy(ctx context.Context, socket, key string) (net.Conn, error) {
	c, err := unixsock.Dial(ctx, socket)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(c, key+"\n"); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// keyedConn is a connection to a session's proxy: it is served only when its first bytes are
// the proxy's key and a newline. The check runs at the first read, in the server's goroutine for
// that connection and under its read deadline, so a client that sends nothing holds no other.
type keyedConn struct {
	net.Conn
	owner *proxy
	once  sync.Once
	ok    bool
}

func (c *keyedConn) Read(b []byte) (int, error) {
	c.once.Do(func() {
		if c.ok = PresentsKey(c.Conn, c.owner.key); !c.ok {
			c.owner.refuseKeyless()
			_ = c.Close()
		}
	})
	if !c.ok {
		return 0, io.EOF
	}
	return c.Conn.Read(b)
}

// refuseKeyless logs, once for the proxy's life, that it closed a connection that did not
// present its key: another process of the engine's user tried to use this session's proxy.
func (p *proxy) refuseKeyless() {
	p.keylessOnce.Do(func() {
		log.Printf("olivares: a session's egress proxy closed a connection that did not present the session's key (another process of the engine's user tried to use it)")
	})
}
