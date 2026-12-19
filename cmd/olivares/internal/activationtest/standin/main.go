// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

// Command standin runs the license service stand-in (package activationtest) as a program, for the tests and walks
// that drive real containers and clusters: they start it on the host, point the engine at it with
// OLIVARES_ACTIVATION_BASE_URL, and switch it between its states with signals while the engine runs.
//
//	standin --listen 127.0.0.1:18443 --key OLV-TEST-BUSINESS=business --download-dir ./channel --lease 5m
//
// SIGUSR1 turns the service down (every route answers 503, as an outage does) or back up; SIGUSR2 makes every
// refresh refused (license_inactive) and closes the doors, or lifts that. Every switch is printed. It serves plain
// http: the engine accepts that only on a loopback address, so it listens on one unless told otherwise.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/sdk/netbind"
)

type keyFlags map[string]string

func (k keyFlags) String() string { return fmt.Sprintf("%d keys", len(k)) }

func (k keyFlags) Set(v string) error {
	key, edition, ok := strings.Cut(strings.TrimSpace(v), "=")
	if !ok || key == "" {
		return errors.New("want KEY=edition (engineer, business or enterprise)")
	}
	switch edition {
	case "engineer", "business", "enterprise":
	default:
		return fmt.Errorf("unknown edition %q (want engineer, business or enterprise)", edition)
	}
	k[key] = edition
	return nil
}

// config is what the flags say.
type config struct {
	listen, addrFile string
	allowPublic      bool
	service          *activationtest.Service
}

func parse(args []string, stderr io.Writer) (*config, error) {
	fs := flag.NewFlagSet("standin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keys := keyFlags{}
	c := &config{}
	var keyFile, signingKey, repoDir, downloadDir, upstream string
	var lease, refreshAfter, term time.Duration
	fs.StringVar(&c.listen, "listen", "127.0.0.1:0", "address to listen on (plain http; the engine accepts it only on loopback)")
	fs.BoolVar(&c.allowPublic, "allow-public", false, "allow binding a non-loopback address in plaintext")
	fs.StringVar(&c.addrFile, "addr-file", "", "write the base URL it listens on to this file once it is listening")
	fs.Var(keys, "key", "a valid activation key and the edition it pays for, KEY=edition (repeatable)")
	fs.StringVar(&keyFile, "key-file", "", "a file of KEY=edition lines, the same as --key")
	fs.StringVar(&signingKey, "signing-key-file", "", "the Ed25519 key that signs licenses and channel credentials: a 32-byte seed or 64-byte private key, hex or base64 (default: the development key)")
	fs.StringVar(&repoDir, "repo-dir", "", "the package channels' local layout, served at /connect/v2/apt/ and /connect/v2/dnf/")
	fs.StringVar(&downloadDir, "download-dir", "", "served at /connect/v2/download/<stable|version>/<set>/<file> from <dir>/<stable|version>/<set>/<file>")
	fs.StringVar(&upstream, "upstream", "", "relay the activation routes to this license service origin instead of answering them")
	fs.DurationVar(&lease, "lease", 0, "the runtime lease of every license (the service's is 72h; 0 means the term)")
	fs.DurationVar(&refreshAfter, "refresh-after", 0, "when a server is told to refresh (default 12h, or half the lease when sooner)")
	fs.DurationVar(&term, "term", 35*24*time.Hour, "a license's paid term")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if keyFile != "" {
		f, err := os.Open(keyFile)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); line != "" && !strings.HasPrefix(line, "#") {
				if err := keys.Set(line); err != nil {
					return nil, fmt.Errorf("%s: %w", keyFile, err)
				}
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	if len(keys) == 0 && upstream == "" {
		return nil, errors.New("give at least one --key or --key-file, or --upstream")
	}
	s := activationtest.New(keys)
	if signingKey != "" {
		priv, err := readSigningKey(signingKey)
		if err != nil {
			return nil, err
		}
		s.Signer = priv
	}
	if s.Signer == nil {
		return nil, errors.New("this build carries no development key: give --signing-key-file")
	}
	s.RepoDir, s.DownloadDir, s.Upstream = repoDir, downloadDir, upstream
	s.Lease, s.RefreshAfter, s.Term = lease, refreshAfter, term
	c.service = s
	return c, nil
}

func readSigningKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(raw))
	b, err := hex.DecodeString(text)
	if err != nil {
		if b, err = base64.StdEncoding.DecodeString(text); err != nil {
			return nil, fmt.Errorf("%s: neither hex nor base64", path)
		}
	}
	switch len(b) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	}
	return nil, fmt.Errorf("%s: %d bytes, want a 32-byte seed or a 64-byte private key", path, len(b))
}

// toggle applies one signal to the stand-in and says what it now does.
func toggle(s *activationtest.Service, sig os.Signal, out io.Writer) {
	s.Set(func(s *activationtest.Service) {
		switch sig {
		case syscall.SIGUSR1:
			s.Down = !s.Down
			fmt.Fprintf(out, "standin: down=%t\n", s.Down)
		case syscall.SIGUSR2:
			if s.Refuse == "" {
				s.Refuse = "license_inactive"
			} else {
				s.Refuse = ""
			}
			fmt.Fprintf(out, "standin: refuse=%q\n", s.Refuse)
		}
	})
}

func main() {
	c, err := parse(os.Args[1:], os.Stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "standin:", err)
		}
		os.Exit(2)
	}
	ln, err := netbind.Listen(context.Background(), "tcp", c.listen, netbind.Policy{
		Component:   "activationtest-standin",
		Purpose:     "license stand-in",
		AllowPublic: c.allowPublic,
		OptIn:       "--allow-public",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "standin:", err)
		os.Exit(1)
	}
	base := "http://" + ln.Addr().String()
	if c.addrFile != "" {
		if err := os.WriteFile(c.addrFile, []byte(base+"\n"), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "standin:", err)
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stdout, "standin: %s listening on %s\n", c.service, base)
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		for sig := range sigs {
			toggle(c.service, sig, os.Stdout)
		}
	}()
	srv := &http.Server{Handler: c.service, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "standin:", err)
		os.Exit(1)
	}
}
