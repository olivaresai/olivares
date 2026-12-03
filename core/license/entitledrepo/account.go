// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"errors"
	"fmt"
	"os/user"
	"strconv"
)

// ServiceAccount is the uid and gid the product's exchange runs as: both from the service user's account entry,
// never from the files it owns, and never root. The appliance's olivares-entitled-repo looks the entry up by the
// product user's name; the purchaser's run looks it up by the owner of the data directory.
func ServiceAccount(u *user.User) (uid, gid int, err error) {
	if u == nil {
		return 0, 0, errors.New("entitledrepo: no account entry")
	}
	uid, uerr := strconv.Atoi(u.Uid)
	gid, gerr := strconv.Atoi(u.Gid)
	switch {
	case uerr != nil || gerr != nil || uid < 0 || gid < 0:
		return 0, 0, fmt.Errorf("entitledrepo: the account %q has no ordinary numeric ids", u.Username)
	case uid == 0:
		return 0, 0, fmt.Errorf("entitledrepo: the account %q is root, which is never the product's user", u.Username)
	}
	return uid, gid, nil
}

// LookupServiceAccount is ServiceAccount for the account entry of uid.
func LookupServiceAccount(uid int) (int, int, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return 0, 0, fmt.Errorf("entitledrepo: look up the account of uid %d: %w", uid, err)
	}
	return ServiceAccount(u)
}

// ProductEnv is the whole environment the product's exchange runs in, as the service user: a fixed path, the C
// locale, the data directory as its home and the cycle as its invocation. Nothing of the caller's environment is
// passed on.
func ProductEnv(dataDir, cycle string) []string {
	return []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C", "HOME=" + dataDir, "INVOCATION_ID=" + cycle}
}
