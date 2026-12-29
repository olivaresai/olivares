// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"cmp"
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
)

// doctorSecretStoreKey compares the store key this host's engine would use with the
// check value its store records, as a start does (confirmSecretStoreKey). It reads
// the store without starting an engine and changes nothing; no key material is in
// what it reports. It is required once there is a key to compare: a key that is not
// the store's fails, since the engine then does not start. engine and dsn name the
// store as serve is given it. What they and the environment leave out is the service's
// (its env file, as serviceStore reads it), else what the data directory records. The
// key and the store are taken from it together: the data directory of a server that
// moved to PostgreSQL can still hold the SQLite store of its first start, which that
// key never sealed.
func doctorSecretStoreKey(ctx context.Context, dataDir, engine, dsn string, getenv func(string) string) doctorCheck {
	c := doctorCheck{Name: "secret-store-key"}
	own := getenv
	config := installConfigFor(dataDir)
	if config != "" {
		service, err := readServerEnvFile(config)
		switch {
		case err != nil && !errors.Is(err, os.ErrNotExist) && (dsn == "" || own(secretStoreKeyEnv) == ""):
			c.Status, c.Detail = "unknown", "the service's configuration "+config+", which names its store and its key, was not used: "+err.Error()
			c.Remediation = "run doctor as root, with that file owned by root and writable only by root"
			return c
		case err == nil:
			flags := serveFlagValues(service["OLIVARES_EXTRA_ARGS"])
			if serves := cmp.Or(flags["engine"], "sqlite"); engine != "" && engine != serves {
				break // the flags name another store than the service's, which its key did not seal
			}
			getenv = func(name string) string { return cmp.Or(own(name), service[name]) }
			if dsn == "" && flags["dsn"] != "" {
				engine = cmp.Or(flags["engine"], "sqlite")
				if dsn, err = resolveDSNRef(ctx, "--dsn", flags["dsn"], getenv); err != nil {
					c.Status, c.Detail = "unknown", "the DSN of the service's store, which "+config+" names, cannot be read"
					c.Remediation = "run doctor as root"
					return c
				}
			}
		}
	}
	key, from, err := dr.SealerKeyInEffect(dataDir, secretStoreKeyFile, secretStoreKeyEnv, getenv)
	defer clear(key)
	if from == secretStoreKeyEnv && own(secretStoreKeyEnv) == "" {
		from += " in " + config
	}
	switch {
	case errors.Is(err, dr.ErrStoreKeyRotationInterrupted):
		c.Status, c.Required, c.Detail = "fail", true, from+" is left from an interrupted rotation of the store's key"
		c.Remediation = "run `olivares keys rotate-store --data-dir " + shellQuote(dataDir) + "` to finish it, or the same command with --abandon to give it up"
		return c
	case err != nil:
		if state := sealerKeyFileState(from); state == keyFileEmpty || state == keyFileNotWhole {
			// No account can read a key that is not there: sealer-keys says what is lost and the way out.
			c.Status, c.Detail, c.Remediation = "unknown", from+" holds no whole key", "see the sealer-keys check"
			return c
		}
		c.Status, c.Detail, c.Remediation = "unknown", "the store key in "+from+" cannot be read", "run doctor as the account that runs the engine, with its environment"
		return c
	case key == nil:
		c.Status, c.Detail = "not_applicable", "no store key yet, so nothing is sealed"
		return c
	}
	sealer, err := secretSealerFromKey(key)
	if err != nil {
		c.Status, c.Detail = "unknown", "the store key in "+from+" cannot be used"
		c.Remediation = "put back the store key the engine uses in " + from + " (32 bytes, base64), then run doctor again"
		return c
	}
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	if engine == "" {
		engine = "sqlite"
	}
	cfg, _, err := offlineStoreConfig(cmd, dataDir, engine, dsn, "")
	if err != nil {
		c.Status, c.Detail = "unknown", "the store of "+dataDir+" cannot be named"
		c.Remediation = "run doctor as the account that runs the engine, with its environment; for a store serve is given by --dsn, pass doctor the same --engine and --dsn"
		return c
	}
	reader, err := coreengine.OpenAuthReader(ctx, cfg)
	if err != nil {
		c.Status, c.Detail, c.Remediation = "unknown", "the store cannot be opened to read", "run doctor as the account that runs the engine, with its environment"
		return c
	}
	defer func() { _ = reader.Close() }()
	recorded, err := auth.CheckSecretStoreKey(ctx, reader, sealer)
	switch {
	case errors.Is(err, auth.ErrSecretStoreKeyMismatch):
		c.Status, c.Required = "fail", true
		c.Detail = auth.ErrSecretStoreKeyMismatch.Error() + ": this host reads it from " + from
		c.Remediation = secretStoreKeyMismatchRemedy(dataDir)
	case err != nil:
		c.Status, c.Detail = "unknown", "the store's secrets cannot be read"
		c.Remediation = "run doctor as the account that runs the engine, with its environment, while the store is reachable"
	case recorded:
		c.Status, c.Required, c.Detail = "pass", true, "the key in "+from+" is the store's"
	default:
		c.Status, c.Required, c.Detail = "pass", true, "the key in "+from+" opens the stored secrets; the store records its check value at the engine's next start"
	}
	return c
}
