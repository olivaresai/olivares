// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Command licensestandin runs the license service stand-in (cmd/olivares/internal/activationtest) as a program, so a
// test host can activate an installed package against it: `olivares activate` with a test key, the signed license
// and channel credential it returns, and the package door that serves a local repository as the entitled channel.
// It is a test tool, never part of the shipped binary.
//
// It listens on a loopback address only (a release build accepts an http license service there and nowhere else),
// signs with an Ed25519 key it generates at start and never writes, and writes that key's public half (standard
// base64) to -public-key, for the host's license trust. Its keys file holds one key per line, `<edition> <key>`
// (edition engineer or business). -term sets the lifetime of the licenses it issues (35 days), so a test can watch one
// expire; -refresh-after when the server is told to refresh (12 hours), so a test can watch a refresh. It logs one line per request: method, path and status; never a key, a token or
// a credential.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/sdk/netbind"
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "licensestandin:", err)
		os.Exit(1)
	}
}

type options struct {
	listen, keys, repo, publicKey string
	term, refreshAfter            time.Duration
}

func parse(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("licensestandin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.listen, "listen", "127.0.0.1:8787", "loopback address to listen on")
	fs.StringVar(&o.keys, "keys", "", "file of `<edition> <key>` lines (edition engineer or business)")
	fs.StringVar(&o.repo, "repo", "", "directory served as the package door (apt/… and dnf/… below it)")
	fs.StringVar(&o.publicKey, "public-key", "", "file to write the signing key's public half to (standard base64)")
	fs.DurationVar(&o.term, "term", 35*24*time.Hour, "lifetime of each license it issues; a short one lets a test see a license expire")
	fs.DurationVar(&o.refreshAfter, "refresh-after", 12*time.Hour, "how long after issuing a license the server is told to refresh")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.keys == "" || o.publicKey == "" {
		return o, errors.New("-keys and -public-key are required")
	}
	if o.term < time.Minute {
		return o, fmt.Errorf("-term %s is shorter than a minute", o.term)
	}
	if o.refreshAfter < time.Minute {
		return o, fmt.Errorf("-refresh-after %s is shorter than a minute", o.refreshAfter)
	}
	host, _, err := net.SplitHostPort(o.listen)
	if err != nil {
		return o, fmt.Errorf("-listen %q: %w", o.listen, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return o, fmt.Errorf("-listen %q is not a loopback address", o.listen)
	}
	return o, nil
}

// readKeys reads `<edition> <key>` lines; blank lines and lines starting with # are skipped.
func readKeys(r io.Reader) (map[string]string, error) {
	keys := map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("keys line %d: want `<edition> <key>`", n)
		}
		switch fields[0] {
		case license.EditionEngineer, license.EditionBusiness:
		default:
			return nil, fmt.Errorf("keys line %d: edition %q is not engineer or business", n, fields[0])
		}
		keys[fields[1]] = fields[0]
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, errors.New("the keys file holds no key")
	}
	return keys, nil
}

// newService is the stand-in with a fresh signing key; the public half goes to publicKeyPath.
func newService(o options) (*activationtest.Service, error) {
	f, err := os.Open(o.keys)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	keys, err := readKeys(f)
	if err != nil {
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(o.publicKey, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return nil, err
	}
	s := activationtest.New(keys)
	s.Signer = priv
	s.RepoDir = o.repo
	if o.term > 0 {
		s.Term = o.term
	}
	if o.refreshAfter > 0 {
		s.RefreshAfter = o.refreshAfter
	}
	return s, nil
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// logged writes one line per request: method, path, status. The path of every route carries no secret.
func logged(h http.Handler, l *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		h.ServeHTTP(sw, r)
		l.Printf("%s %s %d", r.Method, r.URL.Path, sw.code)
	})
}

func run(args []string, stderr io.Writer) error {
	o, err := parse(args, stderr)
	if err != nil {
		return err
	}
	s, err := newService(o)
	if err != nil {
		return err
	}
	ln, err := netbind.Listen(context.Background(), "tcp", o.listen, netbind.Policy{
		Component: "licensestandin",
		Purpose:   "local license service stand-in",
	})
	if err != nil {
		return err
	}
	l := log.New(stderr, "", log.LstdFlags|log.LUTC)
	l.Printf("serving %s on %s, package door %q", s, ln.Addr(), o.repo)
	srv := &http.Server{Handler: logged(s, l), ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}
