// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package localinstall

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The purge deletes the account and the group the installation created. On openSUSE userdel already deletes the
// account's own group (USERGROUPS_ENAB), and groupdel of a group that is gone exits 6: the purge must not fail there.
func TestRemoveServiceAccountSkipsAGroupUserdelAlreadyDeleted(t *testing.T) {
	account := Account{User: "olivares", Group: "olivares", UserCreated: true, GroupCreated: true}
	for _, tc := range []struct {
		name    string
		account Account
		exists  func(string) (bool, error)
		want    []string
	}{
		{"userdel deleted the group too (openSUSE)", account, func(string) (bool, error) { return false, nil },
			[]string{"userdel olivares"}},
		{"the group outlives userdel (AlmaLinux, Debian)", account, func(string) (bool, error) { return true, nil },
			[]string{"userdel olivares", "groupdel olivares"}},
		{"the group database cannot be read: groupdel decides", account,
			func(string) (bool, error) { return false, errors.New("unreadable") },
			[]string{"userdel olivares", "groupdel olivares"}},
		{"only the group was created", Account{User: "olivares", Group: "olivares", GroupCreated: true},
			func(string) (bool, error) { return true, nil }, []string{"groupdel olivares"}},
		{"nothing was created", Account{User: "olivares", Group: "olivares"},
			func(string) (bool, error) {
				t.Fatal("the group was looked up although the installation did not create it")
				return false, nil
			},
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			run := func(name string, args ...string) error {
				calls = append(calls, name+" "+strings.Join(args, " "))
				return nil
			}
			if err := removeServiceAccount(tc.account, run, tc.exists); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("commands = %q, want %q", calls, tc.want)
			}
		})
	}
}

// A groupdel that fails while the group exists is still a failed purge, named as such.
func TestRemoveServiceAccountNamesAFailedGroupdel(t *testing.T) {
	run := func(name string, _ ...string) error {
		if name == "groupdel" {
			return errors.New("exit status 8")
		}
		return nil
	}
	err := removeServiceAccount(Account{User: "olivares", Group: "olivares", UserCreated: true, GroupCreated: true}, run,
		func(string) (bool, error) { return true, nil })
	if err == nil || !strings.Contains(err.Error(), "remove system group olivares: exit status 8") {
		t.Fatalf("err = %v", err)
	}
}
