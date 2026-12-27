// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/secretref"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// secretwire.go is the composition-root half of the runtime secret store and
// reference resolver. It builds (1) the AES-256-GCM sealer the store seals secret
// values under at rest (the federationwire/eventingwire pattern, a dedicated key),
// and (2) the resolver that turns a `<scheme>:<locator>` config reference into a
// live value at Open — env/file/the sealed store built in core, the external
// backends (vault + the cloud secret managers) from the connectors/secretref
// readers, each configured from the engine environment.
//
// Resolution is wired into EVERY Config-with-secrets path: the in-process and
// plugin sources, the identity roster, the knowledge document sources, the notify
// destinations and the Claude managed-agents thread readers — so the literal
// secret never has to live by value in the operator's config file.

const (
	// secretStoreKeyEnv supplies the 32-byte base64 sealer key directly (the HA
	// path: every node must seal/open with the SAME key). Unset => a per-node key
	// file in the data dir.
	secretStoreKeyEnv = dr.SecretStoreKeyEnv
	// secretStoreKeyFile is the on-disk key minted on first boot (0600,
	// fail-closed on wider permissions — the shared secure-package posture).
	secretStoreKeyFile = dr.SecretStoreKeyFile
	// secretStoreNextKeyFile is the key `olivares keys rotate-store` seals the
	// stored secrets under before it becomes secretStoreKeyFile. It exists only
	// while a rotation runs, or after one was interrupted.
	secretStoreNextKeyFile = dr.SecretStoreNextKeyFile
)

// errStoreKeyRotationInterrupted is why no sealer is built while the next key lies
// beside the current one. Which of the two opens the stored secrets is then a
// question only the store answers (cmd_keys_rotate_store.go reads it), and a sealer
// built over the wrong one would open nothing and seal new values under a key the
// rest of the store no longer uses. So the store stays closed: nothing is opened
// and nothing is written until the command has finished the rotation.
var errStoreKeyRotationInterrupted = errors.New("secret-store: the rotation of the store's key was interrupted. " +
	"Stop the engine and run `olivares keys rotate-store` to finish it; until then no stored secret is opened or written")

// newSecretSealer builds the AES-256-GCM sealer for the runtime secret store over
// the engine-held key (env HA-shared key or a 0600 data-dir key file minted on
// first boot). Fail-closed: a malformed env key or an over-permissive key file is
// an error, never a silent downgrade. It mirrors newFederationSealer with a
// distinct key and AAD purpose, so a sealed store secret can never be opened as
// an SSO secret.
func newSecretSealer(dataDir string, getenv func(string) string) (auth.SecretSealer, error) {
	if pending, err := storeKeyRotationPending(dataDir); err != nil {
		return nil, err
	} else if pending {
		return nil, errStoreKeyRotationInterrupted
	}
	var key []byte
	if raw := strings.TrimSpace(getenv(secretStoreKeyEnv)); raw != "" {
		k, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("secret-store: %s must be 32 base64-encoded bytes", secretStoreKeyEnv)
		}
		key = k
	} else {
		k, err := loadOrCreateAEADKey(filepath.Join(dataDir, secretStoreKeyFile))
		if err != nil {
			return nil, err
		}
		key = k
	}
	return secretSealerFromKey(key)
}

// secretSealerFromKey builds the store's sealer over one 32-byte key: the key in
// effect at boot, or either key of a rotation.
func secretSealerFromKey(key []byte) (auth.SecretSealer, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret-store: sealer cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret-store: sealer aead: %w", err)
	}
	return &secretStoreSealer{
		aead:  aead,
		check: dr.SealerKeyProbe(key, secretStoreKeyFile),
		fpKey: auth.DeriveSecretFingerprintKey(key, auth.SecretStoreFingerprintDomain),
	}, nil
}

var _ auth.SecretFingerprinter = (*secretStoreSealer)(nil)

// confirmSecretStoreKey checks the key in effect for this node against the check
// value its store records (auth.ConfirmSecretStoreKey), and records it on a store
// that has none yet when write is true. A key that is not the store's is refused in
// one sentence that says where this node reads its key and what to do; no key
// material is in it.
func confirmSecretStoreKey(ctx context.Context, st store.Store, sealer auth.SecretSealer, write bool, dataDir string, getenv func(string) string) error {
	var err error
	if write {
		err = auth.ConfirmSecretStoreKey(ctx, st, sealer)
	} else {
		_, err = auth.CheckSecretStoreKey(ctx, st, sealer)
	}
	if errors.Is(err, auth.ErrSecretStoreKeyMismatch) {
		return secretStoreKeyMismatch(dataDir, getenv)
	}
	return err
}

// secretStoreKeyMismatch is the refusal of a key that is not the store's: the
// sentence, where this node reads its key, and what to do.
func secretStoreKeyMismatch(dataDir string, getenv func(string) string) error {
	from := filepath.Join(dataDir, secretStoreKeyFile)
	if strings.TrimSpace(getenv(secretStoreKeyEnv)) != "" {
		from = secretStoreKeyEnv
	}
	return exitcode.New(exitcode.Conflict, fmt.Errorf("%w: this node reads it from %s. %s",
		auth.ErrSecretStoreKeyMismatch, from, secretStoreKeyMismatchRemedy(dataDir)))
}

// secretStoreKeyMismatchRemedy is what to do when a node's store key is not the
// key in effect: the refusal and `olivares doctor` both say it.
func secretStoreKeyMismatchRemedy(dataDir string) string {
	return "Give this node the key the store's other nodes use: set " + secretStoreKeyEnv +
		" to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the " +
		secretStoreKeyFile + " this store was sealed under (a backup taken with it holds it). If no node and no backup holds that key any more " +
		"(a single server whose " + secretStoreKeyFile + " a power cut emptied, then removed), stop the engine and run " +
		"`olivares keys reset-store --data-dir " + shellQuote(dataDir) + " --" + resetStoreConfirmFlag + " --actor <who> --reason <why>`: it removes what the lost key sealed, " +
		"and the engine then starts with the key in effect. No stored secret was opened or written."
}

// storeKeyRotationPending reports whether dataDir holds the next key of a rotation
// that has not finished. Anything at that name counts, whatever it is: a path this
// engine cannot read is not evidence that no rotation was interrupted.
func storeKeyRotationPending(dataDir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(dataDir, secretStoreNextKeyFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("secret-store: cannot tell whether a rotation of the store's key was interrupted: %w", err)
	}
}

// refuseStartBesideStoreKeyRotation is the engine's start beside a half-done
// rotation of the store's key: one sentence that names it and the command that
// finishes or abandons it, and nothing opened or written. dataDir "" is the default
// data directory, as boot resolves it; when that cannot be resolved boot reports why.
func refuseStartBesideStoreKeyRotation(dataDir string) error {
	if dataDir == "" {
		resolved, err := defaultDataDir()
		if err != nil {
			return nil
		}
		dataDir = resolved
	}
	pending, err := storeKeyRotationPending(dataDir)
	if err != nil {
		return err
	}
	if !pending {
		return nil
	}
	return exitcode.New(exitcode.Conflict, fmt.Errorf("the rotation of the store's key in %s is half-done (%s is there), so the engine does not start until `olivares keys rotate-store --data-dir %s` finishes it or the same command with --abandon gives it up",
		dataDir, secretStoreNextKeyFile, shellQuote(dataDir)))
}

// errKeyFileNotWhole marks a key file that holds no whole key: empty, cut short or
// not a key at all. Other refusals of a key file (wider permissions, not a regular
// file) are not this: they are IT's to correct.
var errKeyFileNotWhole = errors.New("it holds no whole key")

// readSealerKeyFile reads the 32-byte sealer key at path without ever minting one.
// A missing file is fs.ErrNotExist; a file other accounts can read is refused, as
// at boot (loadOrCreateAEADKey); a file that holds no whole key is errKeyFileNotWhole.
func readSealerKeyFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("secret-store: key file %q is not a regular file; refusing to use it", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secret-store: key file %q is group/world accessible (%v); refusing to use it; repair it with: %s", path, fi.Mode().Perm(), secure.RepairCommand(path, 0o600))
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("secret-store: read key file: %w; repair it with: %s", err, secure.RepairCommand(path, 0o600))
	}
	if err != nil {
		return nil, fmt.Errorf("secret-store: read key file: %w", err)
	}
	key, err := decodeAEADKeyFile(path, b)
	clear(b)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", err, errKeyFileNotWhole)
	}
	return key, nil
}

// stagedSealerKeyPattern is the name a new key is written under before it takes the
// name path: hidden, in the same directory, and still a *.key, so every rule that
// treats key files as key material covers it.
func stagedSealerKeyPattern(path string) string {
	return "." + strings.TrimSuffix(filepath.Base(path), ".key") + "-*.key"
}

// removeStagedSealerKeys removes what an interrupted writeNewSealerKeyFile left
// under the staged name of path and reports how many. Such a file never reached the
// name path, and no seal starts before it has, so no secret is sealed with its key.
func removeStagedSealerKeys(path string) (int, error) {
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), stagedSealerKeyPattern(path)))
	if err != nil {
		return 0, nil // a name Glob cannot read as a pattern has nothing staged under it
	}
	for _, m := range matches {
		if err := os.Remove(m); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("secret-store: remove the new key an interrupted run staged at %s: %w", m, err)
		}
	}
	return len(matches), nil
}

// writeNewSealerKeyFile mints a 32-byte key and writes it to path in the key file's
// own form (base64 and a newline, mode 0600). The name path only ever holds a whole
// key: the key is written and synced under a staged name in the same directory
// (staged, when not nil, is told it is), then linked to path and the directory is
// synced. A link never replaces a file: an existing path is fs.ErrExist. What an
// earlier, interrupted call staged is removed first. The key is returned so the
// caller seals with exactly what the file holds.
func writeNewSealerKeyFile(path string, staged func()) ([]byte, error) {
	if _, err := removeStagedSealerKeys(path); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("secret-store: mint sealer key: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, stagedSealerKeyPattern(path)) // mode 0600
	if err != nil {
		clear(key)
		return nil, err
	}
	name := tmp.Name()
	enc := []byte(base64.StdEncoding.EncodeToString(key) + "\n")
	_, werr := tmp.Write(enc)
	clear(enc)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		clear(key)
		_ = os.Remove(name)
		return nil, fmt.Errorf("secret-store: persist sealer key: %w", err)
	}
	if staged != nil {
		staged()
	}
	if err := os.Link(name, path); err != nil {
		clear(key)
		_ = os.Remove(name)
		return nil, err
	}
	if err := os.Remove(name); err != nil {
		clear(key)
		_ = os.Remove(path)
		return nil, fmt.Errorf("secret-store: remove the staged name of the new key: %w", err)
	}
	if err := syncDir(dir); err != nil {
		clear(key)
		_ = os.Remove(path)
		return nil, err
	}
	return key, nil
}

// secretStoreSealer is AES-256-GCM with the scope bound as AAD, so a sealed secret
// cannot be replayed across scopes. The sealed form is versioned ("v1:" +
// base64(nonce||ciphertext)).
type secretStoreSealer struct {
	aead cipher.AEAD
	// check names the key: the keyed MAC a backup's manifest records for it
	// (dr.SealerKeyProbe), never the key.
	check string
	fpKey []byte
}

// KeyCheck is the check value the store records for its key (auth.SecretKeyChecker).
func (s *secretStoreSealer) KeyCheck() string { return s.check }

// Fingerprint computes a server-keyed display MAC bound to scope and name (auth.SecretFingerprinter).
func (s *secretStoreSealer) Fingerprint(scope model.TenantID, label string, plaintext []byte) string {
	return auth.KeyedSecretFingerprint(s.fpKey, scope, label, plaintext)
}

const secretStoreSealPrefix = "v1:"

func (s *secretStoreSealer) aad(scope model.TenantID) []byte {
	return []byte("secret.store.value|" + scope.String())
}

func (s *secretStoreSealer) Seal(_ context.Context, scope model.TenantID, plaintext []byte) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secret-store: seal nonce: %w", err)
	}
	ct := s.aead.Seal(nil, nonce, plaintext, s.aad(scope))
	return secretStoreSealPrefix + base64.StdEncoding.EncodeToString(append(nonce, ct...)), nil
}

func (s *secretStoreSealer) Open(_ context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	raw, ok := strings.CutPrefix(sealed, secretStoreSealPrefix)
	if !ok {
		return nil, fmt.Errorf("secret-store: unknown sealed-secret version")
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) < s.aead.NonceSize() {
		return nil, fmt.Errorf("secret-store: malformed sealed secret")
	}
	nonce, ct := b[:s.aead.NonceSize()], b[s.aead.NonceSize():]
	pt, err := s.aead.Open(nil, nonce, ct, s.aad(scope))
	if err != nil {
		return nil, fmt.Errorf("secret-store: sealed secret does not open (wrong key or scope)")
	}
	return pt, nil
}

// storeSecretHandler resolves a `store:<name>` (or `db:<name>`) reference to the
// opened value from the sealed runtime secret store, at the global scope (the only
// scope resolves). It satisfies secret.Handler.
type storeSecretHandler struct{ store *auth.SecretStore }

func (h storeSecretHandler) Resolve(ctx context.Context, locator string) ([]byte, error) {
	return h.store.ResolveFor(ctx, auth.GlobalSecretScope, locator, auth.SecretUse{Kind: auth.SecretUseConnector})
}

// secretUsesRecorded says whether a use of a stored secret goes in the record: the record
// of use is Olivares AI Engineer and Business (capability session-secrets),
// read from the one edition value the grant routes read. It is asked at each use, so a
// license applied to a running engine takes effect at the next use.
func secretUsesRecorded() bool {
	return thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), license.EditionEngineer)
}

// newSecretResolver assembles the reference resolver over every wired backend:
// the env and file built-ins, the sealed store (when a store is available — it is
// nil in the storeless collector, where a `store:` reference then fails closed),
// and the external backends (vault + cloud secret managers) the secretref readers
// expose for whichever are configured in the environment. The secretref readers'
// Resolve shape is identical to secret.Handler, so they satisfy it directly.
func newSecretResolver(secretStore *auth.SecretStore, getenv func(string) string, log *slog.Logger) *secret.Resolver {
	// The env handler reads through the engine's getenv (osGetenv in production) so
	// the resolver and the rest of the engine see the SAME environment. A plain
	// getenv cannot tell "unset" from "set empty", so an empty value is treated as
	// absent — either way fail-closed (a referenced env secret must have a value).
	envLookup := func(k string) (string, bool) {
		v := getenv(k)
		return v, v != ""
	}
	handlers := map[string]secret.Handler{
		secret.SchemeEnv:  secret.EnvHandler{Lookup: envLookup},
		secret.SchemeFile: secret.FileHandler{},
	}
	if secretStore != nil {
		handlers[secret.SchemeStore] = storeSecretHandler{store: secretStore}
	}
	for scheme, reader := range secretref.Handlers(getenv, nil, log) {
		handlers[scheme] = reader
	}
	return secret.NewResolver(handlers)
}

// resolveConfig resolves a connector's config references to live values, applying
// the strict no-inline-secret check against the connector's declared secret
// fields. A nil resolver (only the e2e harness, which wires none) passes the
// config through unchanged. desc may be the zero value for a source whose
// descriptor is not known in-process (an out-of-process plugin) — references still
// resolve, the strict check is skipped.
func resolveConfig(ctx context.Context, r *secret.Resolver, desc sdk.Descriptor, cfg sdk.Config) (sdk.Config, error) {
	if r == nil {
		return cfg, nil
	}
	return r.Resolve(ctx, desc, cfg)
}

// --- deferred opens ---------------------------------------------------

// pendingContentSource is a knowledge document source constructed before the
// store existed; boot resolves its config references and Opens it once the store
// (and thus a `store:` reference) is available, then registers it on the module.
type pendingContentSource struct {
	name   string
	kind   string
	src    contentsource.Source
	cfg    sdk.Config
	plugin *externalPluginSpec
	digest string
}

// deferredSecretWiring holds the connectors whose secret-bearing config must be
// resolved and opened AFTER the store exists (they are constructed in buildModules,
// before the store, so their `store:` references can only resolve post-store).
type deferredSecretWiring struct {
	content   []pendingContentSource
	knowledge knowledgeSourceRegistry // the module the opened document sources register on
	rt        *runtime.Runtime
	// connectorDir is boot's scratch dir for firstparty.Extract — handed to the
	// notify dispatcher so out-of-process destination kinds (outputPluginForKind)
	// can extract and launch their embedded plugin binaries (E5).
	connectorDir string
	notify       *connectorDispatcher
	claude       *claudeThreadEventProvider
}

// openAll resolves every deferred connector's config references and opens it, now
// that the store (and the resolver's store handler) exists. A connector whose
// secret cannot resolve, or that fails to open, is logged and SKIPPED — a single
// misconfigured destination/source never aborts boot, and its secret error is
// never logged (it could embed the value). A document source is registered on the
// knowledge module ONLY after it opens (the "only openable sources are wired"
// contract). It runs before rt.Start.
func (d *deferredSecretWiring) openAll(ctx context.Context, r *secret.Resolver, log *slog.Logger) {
	if d == nil {
		return
	}
	for _, p := range d.content {
		if p.plugin != nil {
			resolved, err := resolveConfig(ctx, r, sdk.Descriptor{}, p.cfg)
			if err != nil {
				log.Warn("knowledge: external content-source plugin secret reference could not be resolved; source NOT wired", "name", p.name)
				continue
			}
			if d.rt == nil {
				log.Warn("knowledge: external content-source plugin has no runtime loader; source NOT wired", "name", p.name)
				continue
			}
			raw, err := d.rt.LoadContentSourcePluginVerified(p.plugin.Path, resolved, "", p.digest)
			if err != nil {
				log.Warn("knowledge: failed to load external content-source plugin; source not wired", "name", p.name, "error", err)
				continue
			}
			src := wrapContentSourceConfig(wrapSDKContentSource(raw), p.cfg.Settings)
			if d.knowledge != nil {
				d.knowledge.AddSource(p.name, src)
			}
			log.Info("knowledge: wired EXTERNAL document source (signature verified, checksum-pinned, out-of-process AutoMTLS)", "name", p.name, "digest", p.digest)
			continue
		}
		resolved, err := resolveConfig(ctx, r, p.src.Descriptor(), p.cfg)
		if err != nil {
			log.Warn("knowledge: document source secret reference could not be resolved; not wired", "name", p.name, "kind", p.kind)
			continue
		}
		if err := p.src.Open(ctx, resolved); err != nil {
			log.Warn("knowledge: document source failed to open (configuration error); not wired", "name", p.name, "kind", p.kind)
			continue
		}
		if d.knowledge != nil {
			d.knowledge.AddSource(p.name, p.src)
		}
		log.Info("knowledge: wired document source", "name", p.name, "kind", p.kind)
	}
	if d.notify != nil {
		// Late-bind the plugin-destination loader (boot owns rt and the scratch
		// dir); with either missing, plugin kinds are skipped honestly in openAll.
		d.notify.rt = d.rt
		d.notify.embedDir = d.connectorDir
		d.notify.openAll(ctx, r, log)
	}
	if d.claude != nil {
		d.claude.populate(ctx, r, log)
	}
}
