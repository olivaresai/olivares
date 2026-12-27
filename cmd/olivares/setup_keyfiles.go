// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/olivaresai/olivares/core/secure"
)

// The key files setup is given are read by the engine, as the service account, at its
// next start. Setup checks each one the way the engine will read it and asks again,
// naming the fix, rather than writing a configuration the server crash-loops on (an
// Ed25519 key in a form the engine could not read, and a TLS key at root:olivares 0640,
// were both accepted and both refused at boot).

// checkAuditKeyFile is the engine's read of OLIVARES_AUDIT_SIGNING_KEY_FILE
// (secure.LoadSigningKey: present, not world-readable, an Ed25519 key), plus the
// service account's read of it.
func checkAuditKeyFile(path string) error {
	if _, err := secure.LoadSigningKey(path); err != nil {
		return err
	}
	return serviceCanRead(path, 0o440)
}

// checkTLSKeyFile is the engine's read of an operator TLS key (secure.readSecret: no
// group or other bit), plus the service account's read of it, which then has to be
// its owner.
func checkTLSKeyFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has mode %04o and the engine reads a TLS key only when no group or other bit is set: run `sudo chmod 0600 %s`",
			path, info.Mode().Perm(), shellQuote(path))
	}
	return serviceCanRead(path, 0o400)
}

// checkTLSPair loads the certificate with its key, as the engine does at start.
func checkTLSPair(certPath, keyPath string) error {
	if err := serviceCanRead(certPath, 0o444); err != nil {
		return err
	}
	if _, err := tls.LoadX509KeyPair(certPath, keyPath); err != nil {
		return fmt.Errorf("%s and %s are not a TLS certificate and its key: %w", certPath, keyPath, err)
	}
	return nil
}

// checkClientCAFile is the engine's read of --grpc-client-ca: one or more PEM certificates.
func checkClientCAFile(path string) error {
	body, err := os.ReadFile(path) //nolint:gosec // the operator's own CA bundle
	if err != nil {
		return err
	}
	if !x509.NewCertPool().AppendCertsFromPEM(body) {
		return fmt.Errorf("%s holds no PEM certificate", path)
	}
	return serviceCanRead(path, 0o444)
}

// serviceCanRead reports whether the packaged `olivares` account can read path through
// one of the permission bits in allowed (owner, group or other), and enter every
// directory above it. The account's class is decided as the kernel does: the owner's
// bits when it owns the file, else the group's when the file's group is one of its
// groups (primary or supplementary), else the others'. ACLs are not read, so a file
// an ACL alone opens is refused (setup then asks again; nothing is written). Without
// that account (a host the package did not set up) there is no account to judge for,
// and the account that runs the engine is the operator's to name.
func serviceCanRead(path string, allowed os.FileMode) error {
	u, err := setupServiceUser()
	if err != nil {
		return nil
	}
	svcUID, uerr := strconv.Atoi(u.Uid)
	svcGID, gerr := strconv.Atoi(u.Gid)
	if errors.Join(uerr, gerr) != nil {
		return nil
	}
	groups := map[int]bool{svcGID: true}
	if ids, err := setupServiceGroups(u); err == nil {
		for _, id := range ids {
			if n, err := strconv.Atoi(id); err == nil {
				groups[n] = true
			}
		}
	}
	group := u.Gid
	if g, err := user.LookupGroupId(u.Gid); err == nil {
		group = g.Name
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if uid, gid, known := infoOwnerGroup(info); known && !accountMay(svcUID, groups, uid, gid, info.Mode().Perm()&allowed, 0o4) {
		fix := "sudo chown " + shellQuote(u.Username) + " " + shellQuote(path)
		if allowed&0o040 != 0 {
			fix = "sudo chgrp " + shellQuote(group) + " " + shellQuote(path) + " && sudo chmod g+r " + shellQuote(path)
		}
		return fmt.Errorf("%s (owner %d, group %d, mode %04o) cannot be read by the %s account that runs the engine: run `%s`",
			path, uid, gid, info.Mode().Perm(), u.Username, fix)
	}
	// Every directory from the root down, the first that stops the account named.
	var dirs []string
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		dirs = append([]string{dir}, dirs...)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, dir := range dirs {
		dinfo, err := os.Stat(dir)
		if err != nil {
			return err
		}
		uid, gid, known := infoOwnerGroup(dinfo)
		if !known || accountMay(svcUID, groups, uid, gid, dinfo.Mode().Perm(), 0o1) {
			continue
		}
		return fmt.Errorf("the %s account that runs the engine cannot enter %s (owner %d, group %d, mode %04o), so it cannot read %s: run `sudo chgrp %s %s && sudo chmod g+x %s`",
			u.Username, dir, uid, gid, dinfo.Mode().Perm(), path, shellQuote(group), shellQuote(dir), shellQuote(dir))
	}
	return nil
}

// accountMay reports whether an account (uid, groups) holds bit (0o4 read, 0o1 search)
// on a file of owner uid and group gid with permission perm, by the class the kernel
// picks: owner, else group, else other.
func accountMay(svcUID int, groups map[int]bool, uid, gid int, perm os.FileMode, bit os.FileMode) bool {
	switch {
	case uid == svcUID:
		return perm&(bit<<6) != 0
	case groups[gid]:
		return perm&(bit<<3) != 0
	default:
		return perm&bit != 0
	}
}

// askFile asks for a required path until check accepts it. A refused answer prints why;
// with no more input, the refusal is setup's error.
func (p *prompter) askFile(label string, check func(string) error) string {
	for {
		v := p.askRequired(label)
		if v == "" {
			return ""
		}
		err := check(v)
		if err == nil {
			return v
		}
		p.printf("  %v\n", err)
		if p.eof {
			if p.err == nil {
				p.err = fmt.Errorf("setup: %s: %w", label, err)
			}
			return ""
		}
	}
}
