// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// startPgClient starts a program so that its exec enters a named SELinux domain under the Olivares Server policy, and
// plainly anywhere else: from an operator's shell, on a host without SELinux, under another policy
// (coreconfine.StartInDomain). A variable so a test sees the domain each PostgreSQL client program is started in.
var startPgClient = coreconfine.StartInDomain

// runPgClient runs cmd, a PostgreSQL client program the engine starts (pg_dump, pg_restore), to its end in the domain
// of those programs (coreconfine.PgBackupDomain). That domain alone of the engine's programs reaches the engine's
// database and the dump in backups/: the engine's command domain, where its MCP stdio servers run, reaches neither.
func runPgClient(cmd *exec.Cmd) error {
	if err := startPgClient(cmd, coreconfine.PgBackupDomain); err != nil {
		return err
	}
	return cmd.Wait()
}

// postgresClientEnv is the environment of a PostgreSQL client program the engine runs (pg_dump, pg_restore): its
// own, the service file that carries the DSN, and GSSAPI encryption not asked for, as the engine's own connection
// does not ask for it. libpq's default asks for it whenever it can, which reads the Kerberos configuration and the
// credential cache (the KCM socket of SSSD) on every connection; under SELinux the domain those programs run in
// (runPgClient) reaches neither. An operator who sets PGGSSENCMODE, or a DSN that names gssencmode, still decides.
func postgresClientEnv(serviceFile string) []string {
	env := append(os.Environ(), "PGSERVICEFILE="+serviceFile)
	if _, set := os.LookupEnv("PGGSSENCMODE"); !set {
		env = append(env, "PGGSSENCMODE=disable")
	}
	return env
}

// PostgreSQL service files use literal values, not conninfo quoting or URIs.
// The temporary directory and file keep credentials private until the child exits.
func postgresServiceFile(dsn string) (string, func(), error) {
	body, err := postgresServiceEntry(dsn)
	if err != nil {
		return "", nil, err
	}
	// A confined child's temporary directory (0700): under SELinux the PostgreSQL client programs run in a domain of
	// their own (runPgClient), which reads there and not in the engine's own scratch.
	dir, err := confine.ChildTempDir()
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "pg_service.conf")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

func postgresServiceEntry(dsn string) ([]byte, error) {
	refused := errors.New("PostgreSQL DSN cannot be represented safely in a private service file; use direct connection settings without nested services, line breaks, trailing whitespace or overlong values")
	settings := url.Values{}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil || u.Fragment != "" {
			return nil, refused
		}
		if u.User != nil {
			settings.Set("user", u.User.Username())
			if password, ok := u.User.Password(); ok {
				settings.Set("password", password)
			}
		}
		if u.Host != "" {
			var hosts, ports []string
			for _, host := range strings.Split(u.Host, ",") {
				part, err := url.Parse("postgres://" + host)
				if err != nil {
					return nil, refused
				}
				hosts = append(hosts, part.Hostname())
				ports = append(ports, part.Port())
			}
			settings.Set("host", strings.Join(hosts, ","))
			if strings.Trim(strings.Join(ports, ","), ",") != "" {
				settings.Set("port", strings.Join(ports, ","))
			}
		}
		if u.Path != "" && u.Path != "/" {
			settings.Set("dbname", strings.TrimPrefix(u.Path, "/"))
		}
		// libpq percent-decodes URI query values; '+' remains a literal plus.
		for _, pair := range strings.Split(u.RawQuery, "&") {
			if pair == "" {
				continue
			}
			key, value, ok := strings.Cut(pair, "=")
			if !ok {
				return nil, refused
			}
			key, err = url.PathUnescape(key)
			if err != nil {
				return nil, refused
			}
			value, err = url.PathUnescape(value)
			if err != nil {
				return nil, refused
			}
			if key == "ssl" && value == "true" {
				key, value = "sslmode", "require"
			}
			settings.Set(key, value)
		}
	} else {
		var err error
		settings, err = postgresKeywordSettings(strings.TrimSpace(dsn), "dbname")
		if err != nil {
			return nil, refused
		}
	}
	var keys []string
	for key, values := range settings {
		value := values[len(values)-1]
		// libpq rejects nested services, strips trailing whitespace, and bounds
		// each physical service-file line to fewer than 1023 bytes including LF.
		if key == "service" || strings.HasPrefix(key, "ldap") || key == "" || strings.ContainsAny(key, "= \t\r\n\v\f\x00[]#") || strings.ContainsAny(value, "\r\n\x00") || strings.TrimRight(value, " \t\v\f") != value || len(key)+len(value)+2 >= 1023 {
			return nil, refused
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var body strings.Builder
	body.WriteString("[olivares]\n")
	for _, key := range keys {
		body.WriteString(key + "=" + settings.Get(key) + "\n")
	}
	return []byte(body.String()), nil
}
