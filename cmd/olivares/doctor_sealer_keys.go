// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemaeventing "github.com/olivaresai/olivares/modules/schema/eventing"
)

// doctorSealerKeys reports each sealer key file the engine cannot work with: those without a whole
// key (doctorLostSealerKeys), and those that are there and that the engine refuses as they are, or
// that this account cannot read. The service can have a key, and its PostgreSQL store, from its
// configuration only, which the shell that runs doctor does not have: they are read there, as the
// commands this check advises do (useServerConfigurationToChange, serviceStore). A key supplied
// there or in this environment is not a file and is not looked at.
func doctorSealerKeys(ctx context.Context, o doctorOptions, getenv func(string) string) doctorCheck {
	settings, config, unread := serviceSettings(o.dataDir)
	supplied := func(name string) bool {
		return strings.TrimSpace(getenv(name)) != "" || strings.TrimSpace(settings[name]) != ""
	}
	at := bootConfig{DataDir: o.dataDir, Engine: o.engine, DSN: o.dsn}
	if o.dsn == "" && (!o.engineExplicit || o.engine == string(store.EnginePostgres)) {
		if _, flags, ok := serverPostgresStore(o.dataDir); ok {
			at.Engine, at.DSN, at.OwnerDSN, at.AdminDSN = flags["engine"], flags["dsn"], flags["owner-dsn"], flags["admin-dsn"]
		}
	}
	c := doctorLostSealerKeys(ctx, at, supplied)
	add := func(status, detail, remedy string) {
		if c.Status != "pass" {
			detail, remedy = c.Detail+"; "+detail, c.Remediation+"; "+remedy
		}
		if c.Status != "fail" {
			c.Status = status
		}
		c.Required, c.Detail, c.Remediation = true, detail, remedy
	}
	var closed []string
	for _, spec := range sealerKeySpecs {
		path := filepath.Join(o.dataDir, spec.file)
		if supplied(spec.env) || sealerKeyFileState(path) != keyFileUnusable {
			continue
		}
		if _, err := readAEADKeyFile(path); errors.Is(err, fs.ErrPermission) {
			closed = append(closed, path)
			continue
		}
		add("fail", path+" is there, but the engine refuses it as it is (its mode or its type): from its next start, "+spec.off,
			"it must be a regular file that only the account that runs the engine can use: `chmod 0600 "+shellQuote(path)+"`, then start the engine again")
	}
	if len(closed) > 0 {
		add("unknown", "this account cannot read "+strings.Join(closed, ", "), "run doctor as the account that runs the engine, with its environment")
	}
	if unread != nil && c.Status != "pass" {
		c.Status, c.Required = "unknown", true
		c.Detail += "; but the service's configuration " + config + " was not used (" + unread.Error() + "), and a key that it supplies is not lost"
		c.Remediation = "correct the owner and the mode of " + config + " (a package installs it as root:olivares, mode 0640), then run doctor again"
	}
	return c
}

// doctorLostSealerKeys reports each sealer key file that is empty, cut short, or missing while the
// store keeps something under it (sealerkeys.go): what the store keeps sealed under it, what is off,
// and the command that starts over. A missing file that no start of the engine recorded as lost is
// no fault that doctor can tell: the engine may have the key from its own environment. It opens the
// store that at names to read, starts no engine and changes nothing.
func doctorLostSealerKeys(ctx context.Context, at bootConfig, supplied func(name string) bool) doctorCheck {
	c := doctorCheck{Name: "sealer-keys", Required: true}
	var found []sealerKeyFinding
	unrecorded := 0 // missing files no start recorded as lost, as before a first start
	for _, spec := range sealerKeySpecs {
		if supplied(spec.env) {
			continue
		}
		path := filepath.Join(at.DataDir, spec.file)
		f := sealerKeyFinding{spec: spec, path: path, state: sealerKeyFileState(path)}
		_, markErr := os.Lstat(path + lostKeyMarkerExt)
		switch {
		case f.state == keyFileWhole, f.state == keyFileUnusable:
			continue
		case f.state == keyFileMissing && markErr != nil:
			f.unsaid = true
			unrecorded++
		}
		found = append(found, f)
	}
	pass := func() doctorCheck {
		c.Status, c.Detail, c.Remediation = "pass", "every sealer key file holds a whole key, or the engine makes it at its first start", ""
		return c
	}
	if len(found) == 0 {
		return pass()
	}
	var files []string
	for _, f := range found {
		files = append(files, f.path)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	if at.Engine == "" {
		at.Engine = "sqlite"
	}
	cfg, _, err := offlineStoreConfig(cmd, at.DataDir, at.Engine, at.DSN, at.OwnerDSN)
	if err == nil && at.AdminDSN != "" {
		cfg.AdminDSN, err = resolveDSNRef(ctx, "--admin-dsn", at.AdminDSN, osGetenv)
	}
	var reader coreengine.ExtensionReader
	if err == nil {
		reader, err = coreengine.OpenExtensionReader(ctx, cfg, schemaeventing.SealedProjections()...)
	}
	if err != nil && unrecorded == len(found) {
		return pass() // no store yet, or none doctor can read: the other checks say which
	}
	if err != nil {
		c.Status = "fail"
		c.Detail = strings.Join(files, ", ") + " hold(s) no whole key, and the store could not be read to tell what was sealed under it"
		c.Remediation = "run doctor as the account that runs the engine, with its environment; for a store serve is given by --dsn, pass doctor the same --engine and --dsn"
		return c
	}
	defer func() { _ = reader.Close() }()
	r := sealedReader{auth: reader, view: reader, tenants: func(ctx context.Context) ([]model.TenantID, error) {
		orgs, authoritative, err := reader.ListOrgsVisible(ctx)
		if err != nil {
			return nil, err
		}
		return tenantInventory(ctx, reader, orgs, authoritative)
	}}
	var details, remedies []string
	status := "warn"
	for _, f := range found {
		f.shared = cfg.Engine == store.EnginePostgres
		f.weigh(ctx, r, f.shared)
		if f.unsaid && !f.lost {
			continue // a first start makes it
		}
		details = append(details, f.sentence(at.DataDir))
		if !f.lost {
			continue
		}
		remedies = append(remedies, f.wayOut(at.DataDir))
		if !f.unsaid {
			status = "fail"
		} else if status != "fail" {
			status = "unknown"
		}
	}
	if len(details) == 0 {
		return pass()
	}
	c.Required = status != "unknown"
	c.Status, c.Detail, c.Remediation = status, strings.Join(details, "; "), strings.Join(remedies, "; ")
	if status == "warn" {
		c.Remediation = "start the engine once: it puts a new key in place of each, on the disk"
	}
	return c
}
