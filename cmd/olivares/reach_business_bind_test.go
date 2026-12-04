// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// businessHalfAsking is a Business half that asks for the person's reader.
type businessHalfAsking struct {
	businessHalfNotAsking
	people *reachReader
}

func (h *businessHalfAsking) askPeopleThrough(r reachReader) { h.people = &r }

// businessHalfNotAsking is a Business half that does not.
type businessHalfNotAsking struct{}

func (businessHalfNotAsking) Lists() []api.ReachList { return nil }
func (businessHalfNotAsking) PersonReach(context.Context, model.TenantID, auth.Principal, []string) (map[string][]api.ReachRow, error) {
	return nil, nil
}
func (businessHalfNotAsking) Licensed() bool { return false }
func (businessHalfNotAsking) Within(context.Context, model.TenantID, model.ID, api.ReachSubject) (bool, error) {
	return false, nil
}
func (businessHalfNotAsking) SubjectReach(context.Context, model.TenantID, api.ReachSubject, []string) (api.ReachAnswer, bool, error) {
	return api.ReachAnswer{}, false, nil
}

// TestTheBusinessReachHalfIsHandedThePersonReader: a Business half that answers through people
// gets the person's reader the engine built (the same store and modules), a half that does
// not is wired unchanged, and no half stays the interface's nil, so the server still answers
// a group's and a department's reach with the edition refusal.
func TestTheBusinessReachHalfIsHandedThePersonReader(t *testing.T) {
	var st store.Store
	people := reachReader{st: st, authr: &auth.Authenticator{}}

	asking := &businessHalfAsking{}
	if got := bindReachBusiness(asking, people); got != asking {
		t.Fatalf("bindReachBusiness returned %v, want the half it was given", got)
	}
	if asking.people == nil || asking.people.authr != people.authr {
		t.Fatalf("the Business half was not handed the person's reader: %+v", asking.people)
	}

	notAsking := businessHalfNotAsking{}
	if got := bindReachBusiness(notAsking, people); got != notAsking {
		t.Fatalf("bindReachBusiness changed a half that does not ask: %v", got)
	}

	if got := bindReachBusiness(nil, people); got != nil {
		t.Fatalf("bindReachBusiness(nil) = %v, want the interface's nil", got)
	}
}
