// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// A secret given as a flag value is readable by every local account in
// /proc/<pid>/cmdline and stays in shell history. Every such flag keeps
// working, because scripts use it, and gets a form that keeps the value out of
// argv:
//
//   - a DSN flag takes a file:<path> or env:<VAR> reference (resolveDSNRef), as
//     it already did;
//   - a flag with a <name>-file sibling reads a file, or - for stdin;
//   - any other secret flag (the hooks' and upgrade's --token) now takes the same
//     file:<path> or env:<VAR> reference, resolved here by resolveDSNRef.
//
// When the value itself is on argv, one stderr line names the safe form.
// Flags that already print their own line (the client --token, --password,
// --setup-token) are not wrapped, so each invocation says it once.

// secretArgvDSNFlags carry a connection string, which holds a secret only when
// it holds a password.
var secretArgvDSNFlags = map[string]bool{
	"dsn": true, "owner-dsn": true, "admin-dsn": true, "direct-dsn": true, "superuser-dsn": true, "scratch-dsn": true,
}

// secretArgvValueFlags carry the secret itself. --token is wrapped only where no
// --token-file sibling exists: where one does, authClientFlags warns already.
var secretArgvValueFlags = map[string]bool{"value": true, "token": true}

// secretArgvNotice wraps one secret-bearing flag.
type secretArgvNotice struct {
	pflag.Value
	cmd    *cobra.Command
	name   string
	dsn    bool
	safe   string // the form the notice names
	refs   bool   // resolve a file:/env: reference here
	warned bool
}

func (s *secretArgvNotice) Set(v string) error {
	if s.refs && isStorelessRef(v) {
		resolved, err := resolveDSNRef(context.Background(), "--"+s.name, v, osGetenv)
		if err != nil {
			return err
		}
		return s.Value.Set(resolved)
	}
	if !s.warned && ((s.dsn && dsnHasPassword(v)) || (!s.dsn && v != "")) {
		s.warned = true
		fmt.Fprintf(s.cmd.ErrOrStderr(),
			"WARNING: --%s puts a secret in this host's process list and in your shell history; %s\n", s.name, s.safe)
	}
	return s.Value.Set(v)
}

// isStorelessRef reports a file:<path> or env:<VAR> reference.
func isStorelessRef(v string) bool {
	return strings.HasPrefix(v, "file:") || strings.HasPrefix(v, "env:")
}

// dsnHasPassword reports a literal DSN that carries a password, in either the URL
// form (postgres://user:pw@host/db, ?password=) or the keyword form (password=pw).
// A reference, a SQLite path or a password-less DSN carries none.
func dsnHasPassword(v string) bool {
	if v == "" || isStorelessRef(v) {
		return false
	}
	if u, err := url.Parse(v); err == nil && strings.Contains(v, "://") {
		if pw, ok := u.User.Password(); ok && pw != "" {
			return true
		}
		return u.Query().Get("password") != ""
	}
	for _, field := range strings.Fields(v) {
		if k, val, ok := strings.Cut(field, "="); ok && strings.EqualFold(strings.TrimSpace(k), "password") && val != "" {
			return true
		}
	}
	return false
}

// enforceSecretArgvNotices wraps every secret-bearing string flag of the tree.
func enforceSecretArgvNotices(root *cobra.Command) {
	walkCommands(root, func(c *cobra.Command) {
		for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
			fs.VisitAll(func(f *pflag.Flag) {
				if _, done := f.Value.(*secretArgvNotice); done || f.Value.Type() != "string" {
					return
				}
				n := &secretArgvNotice{Value: f.Value, cmd: c, name: f.Name}
				switch {
				case secretArgvDSNFlags[f.Name]:
					n.dsn = true
					n.safe = fmt.Sprintf("use --%s file:<path> or --%s env:<VAR>", f.Name, f.Name)
				case !secretArgvValueFlags[f.Name]:
					return
				case fs.Lookup(f.Name+"-file") != nil:
					if f.Name == "token" {
						return // authClientFlags prints cliTokenArgvWarning
					}
					n.safe = fmt.Sprintf("use --%s-file <path> (or - for stdin)", f.Name)
				default:
					n.refs = true
					n.safe = fmt.Sprintf("use --%s env:<VAR> or --%s file:<path>", f.Name, f.Name)
				}
				f.Value = n
			})
		}
	})
}
