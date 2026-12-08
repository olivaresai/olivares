// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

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

// isUnsupportedTransactionTimeoutError reports whether pg_restore aborted because a
// PostgreSQL 17+ client emitted "SET transaction_timeout = 0;" against a PostgreSQL
// server older than 17 (which has no transaction_timeout GUC).
func isUnsupportedTransactionTimeoutError(stderrText string) bool {
	return strings.Contains(stderrText, `unrecognized configuration parameter "transaction_timeout"`)
}

// siblingPgClient finds a companion PostgreSQL client binary (such as psql) in the same
// directory as bin (for example /usr/lib/postgresql/17/bin/pg_restore -> psql), falling
// back to the bare program name on PATH. Using the exact sibling keeps client major
// features (including \restrict / \unrestrict in PostgreSQL 17.6+) matched.
func siblingPgClient(bin, name string) string {
	dir := ""
	if strings.ContainsRune(bin, filepath.Separator) {
		dir = filepath.Dir(bin)
	} else if resolved, err := exec.LookPath(bin); err == nil {
		dir = filepath.Dir(resolved)
	}
	if dir != "" {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return name
}

// errPgRestoreOutcomeUnknown marks a restore failure whose server-side commit outcome
// cannot be proven (for example, a lost connection while COMMIT was in flight, or an
// interrupt after commit may have been sent). Callers must not claim nothing was written
// and must not roll back signing custody blindly behind an uncertain database state.
var errPgRestoreOutcomeUnknown = errors.New("restore commit outcome unknown")

// restoreCommitOutcomeInDoubt reports whether a PostgreSQL client failure leaves the
// transaction's server-side commit outcome uncertain.
func restoreCommitOutcomeInDoubt(stderrText string, ctxInterrupted bool) bool {
	if ctxInterrupted {
		return true
	}
	for _, needle := range []string{
		"Command was: COMMIT",
		"connection to server was lost",
		"server closed the connection unexpectedly",
		"already committed locally",
		"could not receive data from server",
		"could not send data to server",
	} {
		if strings.Contains(stderrText, needle) {
			return true
		}
	}
	return false
}

// isPsqlDefiniteRollbackError reports whether a psql exit after COMMIT was sent still
// proves the server answered with a SQL error (exit status 3 under ON_ERROR_STOP=1)
// rather than a connection drop or signal kill.
func isPsqlDefiniteRollbackError(err error, stderrText string) bool {
	if restoreCommitOutcomeInDoubt(stderrText, false) {
		return false
	}
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 3 && strings.Contains(stderrText, "ERROR:")
}

// isPgRestorePreambleLine reports whether a complete, CRLF-trimmed line belongs to the
// leading session-setup preamble emitted by pg_restore --file=- (with or without
// --single-transaction) before the first schema or data statement.
func isPgRestorePreambleLine(line []byte) bool {
	if len(line) == 0 {
		return true
	}
	if bytes.HasPrefix(line, []byte("--")) {
		return true
	}
	if bytes.HasPrefix(line, []byte(`\restrict`)) {
		return true
	}
	if bytes.Equal(line, []byte("BEGIN;")) {
		return true
	}
	if bytes.HasPrefix(line, []byte("SET ")) && bytes.HasSuffix(line, []byte(";")) {
		return true
	}
	if bytes.HasPrefix(line, []byte("SELECT pg_catalog.set_config(")) && bytes.HasSuffix(line, []byte(");")) {
		return true
	}
	return false
}

// isPgRestoreTrailerLine reports whether a complete, CRLF-trimmed line may follow the
// final COMMIT; of pg_restore --single-transaction --file=- before EOF.
func isPgRestoreTrailerLine(line []byte) bool {
	return len(line) == 0 ||
		bytes.HasPrefix(line, []byte("--")) ||
		bytes.HasPrefix(line, []byte(`\unrestrict`))
}

// filterUnsupportedPgRestoreSQL copies plain SQL emitted by pg_restore --file=- from src
// to dst, dropping only exact "SET transaction_timeout = 0;" directives inside the leading
// session-setup preamble (before the first schema or data statement). Once the preamble
// ends, every remaining byte (including function bodies, COMMENT literals, COPY data rows,
// and large-object payloads) is streamed verbatim in bounded memory.
func filterUnsupportedPgRestoreSQL(dst io.Writer, src io.Reader) error {
	r := bufio.NewReaderSize(src, 256<<10)
	w := bufio.NewWriterSize(dst, 256<<10)
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if err == bufio.ErrBufferFull {
				// Preamble lines are short session statements; an oversized line marks
				// the end of the preamble and streams verbatim from here on.
				if _, werr := w.Write(chunk); werr != nil {
					return werr
				}
				if _, cerr := io.Copy(w, r); cerr != nil {
					return cerr
				}
				return w.Flush()
			}
			trimmed := bytes.TrimRight(chunk, "\r\n")
			// Drop the PostgreSQL 17+ preamble directive incompatible with PG <17.
			if !bytes.Equal(trimmed, []byte("SET transaction_timeout = 0;")) {
				if isPgRestorePreambleLine(trimmed) {
					if _, werr := w.Write(chunk); werr != nil {
						return werr
					}
				} else {
					// First non-preamble line: pass this line and the rest of the dump verbatim.
					if _, werr := w.Write(chunk); werr != nil {
						return werr
					}
					if _, cerr := io.Copy(w, r); cerr != nil {
						return cerr
					}
					return w.Flush()
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return w.Flush()
		}
		if err != nil {
			return err
		}
	}
}

// streamPgRestoreSQLHoldingCommit filters src (the output of pg_restore --single-transaction
// --file=-) into dst in bounded memory:
//   - Drops only exact "SET transaction_timeout = 0;" directives inside the leading
//     session-setup preamble (before the first schema or data statement).
//   - Guarantees the script opens one transaction (keeping pg_restore's preamble BEGIN;
//     or injecting BEGIN; before the first non-preamble line if absent).
//   - Holds back ONLY the final trailing COMMIT; (and any trailing comments, blank lines,
//     or \unrestrict line after it before EOF) and returns those bytes so the caller sends
//     COMMIT; to psql only AFTER pg_restore exits 0. Any literal "COMMIT;" inside a
//     function body, comment, or COPY row is followed by non-trailer content and is
//     forwarded verbatim.
func streamPgRestoreSQLHoldingCommit(dst io.Writer, src io.Reader) ([]byte, error) {
	const maxHeldTrailerBytes = 64 << 10

	r := bufio.NewReaderSize(src, 256<<10)
	w := bufio.NewWriterSize(dst, 256<<10)

	inPreamble := true
	sawBegin := false
	var held [][]byte
	heldBytes := 0

	flushHeld := func() error {
		for _, b := range held {
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		held = held[:0]
		heldBytes = 0
		return nil
	}

	writeBodyLine := func(chunk, trimmed []byte) error {
		if len(held) == 0 {
			if bytes.Equal(trimmed, []byte("COMMIT;")) {
				held = append(held, bytes.Clone(chunk))
				heldBytes = len(chunk)
				return w.Flush()
			}
			_, err := w.Write(chunk)
			return err
		}
		if bytes.Equal(trimmed, []byte("COMMIT;")) {
			if err := flushHeld(); err != nil {
				return err
			}
			held = append(held, bytes.Clone(chunk))
			heldBytes = len(chunk)
			return w.Flush()
		}
		if isPgRestoreTrailerLine(trimmed) && heldBytes+len(chunk) <= maxHeldTrailerBytes {
			held = append(held, bytes.Clone(chunk))
			heldBytes += len(chunk)
			return nil
		}
		if err := flushHeld(); err != nil {
			return err
		}
		_, err := w.Write(chunk)
		return err
	}

	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if err == bufio.ErrBufferFull {
				if inPreamble {
					if !sawBegin {
						if _, werr := w.WriteString("BEGIN;\n"); werr != nil {
							return nil, werr
						}
						sawBegin = true
					}
					inPreamble = false
				}
				if len(held) > 0 {
					if ferr := flushHeld(); ferr != nil {
						return nil, ferr
					}
				}
				if _, werr := w.Write(chunk); werr != nil {
					return nil, werr
				}
				for err == bufio.ErrBufferFull {
					chunk, err = r.ReadSlice('\n')
					if len(chunk) > 0 {
						if _, werr := w.Write(chunk); werr != nil {
							return nil, werr
						}
					}
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return nil, err
				}
				continue
			}

			trimmed := bytes.TrimRight(chunk, "\r\n")
			if inPreamble {
				// Drop the PostgreSQL 17+ preamble directive incompatible with PG <17.
				if !bytes.Equal(trimmed, []byte("SET transaction_timeout = 0;")) {
					if isPgRestorePreambleLine(trimmed) {
						if bytes.Equal(trimmed, []byte("BEGIN;")) {
							sawBegin = true
						}
						if _, werr := w.Write(chunk); werr != nil {
							return nil, werr
						}
					} else {
						inPreamble = false
						if !sawBegin {
							if _, werr := w.WriteString("BEGIN;\n"); werr != nil {
								return nil, werr
							}
							sawBegin = true
						}
						if werr := writeBodyLine(chunk, trimmed); werr != nil {
							return nil, werr
						}
					}
				}
			} else {
				if werr := writeBodyLine(chunk, trimmed); werr != nil {
					return nil, werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}

	if err := w.Flush(); err != nil {
		return nil, err
	}
	if len(held) > 0 {
		var trailing bytes.Buffer
		for _, b := range held {
			trailing.Write(b)
		}
		return trailing.Bytes(), nil
	}
	if sawBegin {
		return []byte("COMMIT;\n"), nil
	}
	return nil, nil
}

// runPgRestoreViaFilteredPsql replays a custom-format dump into service=olivares in a
// single transaction by streaming pg_restore --single-transaction --file=- through
// streamPgRestoreSQLHoldingCommit into the companion psql client (--no-psqlrc
// --set=ON_ERROR_STOP=1).
//
// Passing --single-transaction to pg_restore suppresses inner BEGIN;/COMMIT; wrappers
// around large-object data, while holding back the trailing COMMIT; until pg_restore
// exits 0 guarantees psql can never commit a partial or failed stream. Both programs
// execute in coreconfine.PgBackupDomain with the same private service file.
func runPgRestoreViaFilteredPsql(ctx context.Context, pgRestoreBin, serviceFile, in, list string, replace bool) (string, bool, error) {
	pipeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	dumpArgs := []string{"--no-owner", "--no-privileges", "--single-transaction"}
	if replace {
		dumpArgs = append(dumpArgs, "--clean", "--if-exists")
	}
	if list != "" {
		dumpArgs = append(dumpArgs, "--use-list", list)
	}
	dumpArgs = append(dumpArgs, "--file=-", in)

	dumpCmd := exec.CommandContext(pipeCtx, pgRestoreBin, dumpArgs...) // #nosec G204 -- operator-configured pg_restore path; fixed arguments
	dumpCmd.Env = postgresClientEnv(serviceFile)
	dumpCmd.WaitDelay = 5 * time.Second
	dumpStderr := &tailBuffer{max: 64 << 10}
	dumpCmd.Stderr = io.MultiWriter(os.Stderr, dumpStderr)
	dumpStdout, err := dumpCmd.StdoutPipe()
	if err != nil {
		return "", false, fmt.Errorf("pg_restore: stdout pipe: %w", err)
	}

	psqlBin := siblingPgClient(pgRestoreBin, "psql")
	psqlCmd := exec.CommandContext(pipeCtx, psqlBin, "--no-psqlrc", "--set=ON_ERROR_STOP=1", "--dbname", "service=olivares") // #nosec G204 -- companion psql for configured pg_restore; fixed arguments
	psqlCmd.Env = postgresClientEnv(serviceFile)
	psqlCmd.WaitDelay = 5 * time.Second
	psqlCmd.Stdout = io.Discard
	psqlStderr := &tailBuffer{max: 64 << 10}
	psqlCmd.Stderr = io.MultiWriter(os.Stderr, psqlStderr)
	psqlStdin, err := psqlCmd.StdinPipe()
	if err != nil {
		return "", false, fmt.Errorf("psql: stdin pipe: %w", err)
	}

	if err := startPgClient(dumpCmd, coreconfine.PgBackupDomain); err != nil {
		_ = psqlStdin.Close()
		return dumpStderr.String(), false, pgClientFailure("pg_restore", pgRestoreBin, err, dumpStderr)
	}
	if err := startPgClient(psqlCmd, coreconfine.PgBackupDomain); err != nil {
		cancel()
		_ = dumpStdout.Close()
		_ = psqlStdin.Close()
		_ = dumpCmd.Wait()
		return psqlStderr.String(), false, pgClientFailure("psql", psqlBin, err, psqlStderr)
	}

	type streamResult struct {
		trailing []byte
		err      error
	}
	copyDone := make(chan streamResult, 1)
	go func() {
		// Hold back the final COMMIT; and keep psqlStdin open until pg_restore exits 0.
		trailing, serr := streamPgRestoreSQLHoldingCommit(psqlStdin, dumpStdout)
		copyDone <- streamResult{trailing: trailing, err: serr}
	}()

	res := <-copyDone
	if res.err != nil {
		// Stop both children before waiting: pg_restore may still be writing to
		// dumpStdout if psql exited early, and COMMIT; has not been sent. Kill and
		// reap psql before closing stdin so there is no race on disconnect.
		cancel()
		if dumpCmd.Process != nil {
			_ = dumpCmd.Process.Kill()
		}
		if psqlCmd.Process != nil {
			_ = psqlCmd.Process.Kill()
		}
		psqlErr := psqlCmd.Wait()
		_ = psqlStdin.Close()
		dumpErr := dumpCmd.Wait()
		psqlOut := psqlStderr.String()
		if psqlErr != nil && strings.TrimSpace(psqlOut) != "" {
			return psqlOut, restoreCommitOutcomeInDoubt(psqlOut, ctx.Err() != nil), pgClientFailure("psql", psqlBin, psqlErr, psqlStderr)
		}
		if dumpErr != nil && strings.TrimSpace(dumpStderr.String()) != "" {
			return dumpStderr.String(), ctx.Err() != nil, pgClientFailure("pg_restore", pgRestoreBin, dumpErr, dumpStderr)
		}
		return "", ctx.Err() != nil, fmt.Errorf("pg_restore compatibility stream: %w", res.err)
	}

	dumpErr := dumpCmd.Wait()
	if dumpErr != nil {
		// COMMIT; was held back and never written to psqlStdin; kill and reap psql
		// before closing stdin so PostgreSQL rolls back the open single transaction.
		cancel()
		if psqlCmd.Process != nil {
			_ = psqlCmd.Process.Kill()
		}
		_ = psqlCmd.Wait()
		_ = psqlStdin.Close()
		return dumpStderr.String(), false, pgClientFailure("pg_restore", pgRestoreBin, dumpErr, dumpStderr)
	}

	commitSent := false
	var writeTrailingErr error
	if len(res.trailing) > 0 {
		commitSent = true
		if _, writeTrailingErr = psqlStdin.Write(res.trailing); writeTrailingErr != nil {
			if errors.Is(writeTrailingErr, syscall.EPIPE) {
				// psql had already closed stdin (e.g. exited on ON_ERROR_STOP before COMMIT).
				commitSent = false
			}
		}
	}
	closeErr := psqlStdin.Close()
	psqlErr := psqlCmd.Wait()
	if psqlErr != nil {
		psqlOut := psqlStderr.String()
		unknown := restoreCommitOutcomeInDoubt(psqlOut, ctx.Err() != nil)
		if !unknown && commitSent && !isPsqlDefiniteRollbackError(psqlErr, psqlOut) {
			unknown = true
		}
		return psqlOut, unknown, pgClientFailure("psql", psqlBin, psqlErr, psqlStderr)
	}
	if writeTrailingErr != nil {
		return psqlStderr.String(), commitSent, fmt.Errorf("psql: write commit: %w", writeTrailingErr)
	}
	if closeErr != nil {
		return psqlStderr.String(), commitSent, fmt.Errorf("psql: close stdin: %w", closeErr)
	}
	return "", false, nil
}
