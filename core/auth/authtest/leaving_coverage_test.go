// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package authtest

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestLeavingCancelAtExactLimit(t *testing.T) {
	l := NewLeaving(context.Background(), 2)
	defer l.Close()

	if l.Reads() != 0 {
		t.Fatalf("initial Reads() = %d, want 0", l.Reads())
	}
	if l.Left() {
		t.Fatal("initial Left() = true, want false")
	}

	if err := l.Err(); err != nil {
		t.Fatalf("read 1 Err() = %v, want nil", err)
	}
	if l.Reads() != 1 || l.Left() {
		t.Fatalf("after read 1: Reads()=%d Left()=%v", l.Reads(), l.Left())
	}

	select {
	case <-l.Done():
		t.Fatal("read 2 Done() closed early")
	default:
	}
	if l.Reads() != 2 || l.Left() {
		t.Fatalf("after read 2: Reads()=%d Left()=%v", l.Reads(), l.Left())
	}

	if err := l.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("read 3 Err() = %v, want context.Canceled", err)
	}
	if l.Reads() != 3 || !l.Left() {
		t.Fatalf("after read 3: Reads()=%d Left()=%v", l.Reads(), l.Left())
	}

	// Close after cancellation must remain safe and idempotent.
	l.Close()
	if !l.Left() {
		t.Fatal("Left() = false after Close()")
	}
}

func TestLeavingZeroLimitCancelsOnFirstRead(t *testing.T) {
	l := NewLeaving(context.Background(), 0)
	defer l.Close()

	select {
	case <-l.Done():
	default:
		t.Fatal("zero-limit Leaving did not cancel on first Done() read")
	}
	if l.Reads() != 1 || !l.Left() {
		t.Fatalf("after first read: Reads()=%d Left()=%v", l.Reads(), l.Left())
	}
}

func TestLeavingChildContextPropagatesCancellation(t *testing.T) {
	// context.WithCancel calls parent.Done() twice during propagation setup.
	l := NewLeaving(context.Background(), 3)
	defer l.Close()

	child, cancel := context.WithCancel(l)
	defer cancel()

	if err := l.Err(); err != nil {
		t.Fatalf("read 1 Err() = %v, want nil", err)
	}
	if child.Err() != nil {
		t.Fatalf("child Err() before limit = %v, want nil", child.Err())
	}
	if err := l.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("read 2 Err() = %v, want context.Canceled", err)
	}
	if !errors.Is(child.Err(), context.Canceled) {
		t.Fatalf("child Err() after limit = %v, want context.Canceled", child.Err())
	}
}

func TestStayingWaitsUntilClose(t *testing.T) {
	s := Staying(context.Background())
	for i := int64(1); i <= 5; i++ {
		if err := s.Err(); err != nil {
			t.Fatalf("read %d Err() = %v, want nil", i, err)
		}
		if s.Reads() != i || s.Left() {
			t.Fatalf("read %d: Reads()=%d Left()=%v", i, s.Reads(), s.Left())
		}
	}
	s.Close()
	if !s.Left() {
		t.Fatal("Staying Left() = false after Close()")
	}
	if err := s.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Staying Err() after Close() = %v, want context.Canceled", err)
	}
}

type stubStore struct {
	store.Store
	scope store.AuthScope
}

func (s *stubStore) AuthMutate(_ context.Context, fn func(store.AuthScope) error) error {
	return fn(s.scope)
}

type stubAuthScope struct {
	store.AuthScope
	users        store.MutableRepository[model.User]
	groups       store.Repository[model.UserGroup]
	groupMembers store.Repository[model.UserGroupMember]
}

func (s *stubAuthScope) Users() store.MutableRepository[model.User] { return s.users }
func (s *stubAuthScope) Groups() store.Repository[model.UserGroup]  { return s.groups }
func (s *stubAuthScope) GroupMembers() store.Repository[model.UserGroupMember] {
	return s.groupMembers
}

type nonLockingUserRepo struct {
	store.MutableRepository[model.User]
}

type lockingUserRepo struct {
	store.MutableRepository[model.User]
	users   map[model.ID]model.User
	lockErr error
	updated int
}

func (r *lockingUserRepo) Lock(_ context.Context, id model.ID) (model.User, error) {
	if r.lockErr != nil {
		return model.User{}, r.lockErr
	}
	u, ok := r.users[id]
	if !ok {
		return model.User{}, store.ErrNotFound
	}
	return u, nil
}

func (r *lockingUserRepo) Update(_ context.Context, u model.User) (model.User, error) {
	r.updated++
	r.users[u.ID] = u
	return u, nil
}

func TestWriteUserDirectoryUnavailableWhenUsersNotRowLocker(t *testing.T) {
	st := &stubStore{scope: &stubAuthScope{users: nonLockingUserRepo{}}}
	err := WriteUser(context.Background(), st, model.NewID(), func(*model.User) {})
	if !errors.Is(err, store.ErrDirectoryUnavailable) {
		t.Fatalf("WriteUser() = %v, want store.ErrDirectoryUnavailable", err)
	}
}

func TestWriteUserAndEditUserLockAndUpdate(t *testing.T) {
	uid := model.NewID()
	repo := &lockingUserRepo{
		users: map[model.ID]model.User{
			uid: {BaseFields: model.BaseFields{ID: uid}, DisplayName: "Before"},
		},
	}
	st := &stubStore{scope: &stubAuthScope{users: repo}}

	if err := WriteUser(context.Background(), st, uid, func(u *model.User) {
		u.DisplayName = "After"
	}); err != nil {
		t.Fatalf("WriteUser() error = %v", err)
	}
	if repo.users[uid].DisplayName != "After" || repo.updated != 1 {
		t.Fatalf("user=%q updated=%d, want After/1", repo.users[uid].DisplayName, repo.updated)
	}

	EditUser(t, st, uid, func(u *model.User) {
		u.DisplayName = "Edited"
	})
	if repo.users[uid].DisplayName != "Edited" || repo.updated != 2 {
		t.Fatalf("user=%q updated=%d, want Edited/2", repo.users[uid].DisplayName, repo.updated)
	}

	sentinel := errors.New("lock failed")
	repo.lockErr = sentinel
	if err := WriteUser(context.Background(), st, uid, func(*model.User) {}); !errors.Is(err, sentinel) {
		t.Fatalf("WriteUser() lock error = %v, want %v", err, sentinel)
	}
	if repo.updated != 2 {
		t.Fatalf("updated = %d after lock failure, want 2", repo.updated)
	}
}

type memGroupRepo struct {
	store.Repository[model.UserGroup]
	rows map[model.ID]model.UserGroup
}

func (r *memGroupRepo) Create(_ context.Context, g model.UserGroup) (model.UserGroup, error) {
	if g.ID == "" {
		g.ID = model.NewID()
	}
	r.rows[g.ID] = g
	return g, nil
}

func (r *memGroupRepo) Get(_ context.Context, id model.ID) (model.UserGroup, error) {
	g, ok := r.rows[id]
	if !ok {
		return model.UserGroup{}, store.ErrNotFound
	}
	return g, nil
}

func (r *memGroupRepo) Update(_ context.Context, g model.UserGroup) (model.UserGroup, error) {
	r.rows[g.ID] = g
	return g, nil
}

func (r *memGroupRepo) Delete(_ context.Context, id model.ID) error {
	delete(r.rows, id)
	return nil
}

type memGroupMemberRepo struct {
	store.Repository[model.UserGroupMember]
	rows map[model.ID]model.UserGroupMember
}

func (r *memGroupMemberRepo) Create(_ context.Context, m model.UserGroupMember) (model.UserGroupMember, error) {
	if m.ID == "" {
		m.ID = model.NewID()
	}
	r.rows[m.ID] = m
	return m, nil
}

func (r *memGroupMemberRepo) List(_ context.Context, q model.Query) ([]model.UserGroupMember, model.Page, error) {
	var target string
	for _, f := range q.Filters {
		if f.Column == "group_id" {
			target, _ = f.Value.(string)
		}
	}
	var out []model.UserGroupMember
	for _, m := range r.rows {
		if target == "" || m.GroupID.String() == target {
			out = append(out, m)
		}
	}
	return out, model.Page{}, nil
}

func (r *memGroupMemberRepo) Delete(_ context.Context, id model.ID) error {
	delete(r.rows, id)
	return nil
}

func TestGroupEditNestSetMembersAndDelete(t *testing.T) {
	groups := &memGroupRepo{rows: map[model.ID]model.UserGroup{}}
	members := &memGroupMemberRepo{rows: map[model.ID]model.UserGroupMember{}}
	st := &stubStore{scope: &stubAuthScope{groups: groups, groupMembers: members}}

	tenant := model.TenantID(model.NewID())
	u1, u2, u3 := model.NewID(), model.NewID(), model.NewID()

	parent := Group(t, st, tenant, "Parent", "ext-parent")
	child := Group(t, st, tenant, "Child", "ext-child", u1, u2)
	if child.Group.DisplayName != "Child" || child.Group.ExternalID != "ext-child" {
		t.Fatalf("unexpected group: %+v", child.Group)
	}
	if len(members.rows) != 2 {
		t.Fatalf("initial member count = %d, want 2", len(members.rows))
	}

	edited := Edit(t, st, child.Group.ID, func(g *model.UserGroup) {
		g.DisplayName = "Child Renamed"
	})
	if edited.DisplayName != "Child Renamed" {
		t.Fatalf("edited DisplayName = %q, want Child Renamed", edited.DisplayName)
	}

	Nest(t, st, child.Group.ID, parent.Group.ID)
	if groups.rows[child.Group.ID].ParentGroupID != parent.Group.ID {
		t.Fatalf("ParentGroupID = %s, want %s", groups.rows[child.Group.ID].ParentGroupID, parent.Group.ID)
	}
	Nest(t, st, child.Group.ID, "")
	if groups.rows[child.Group.ID].ParentGroupID != "" {
		t.Fatalf("ParentGroupID after un-nest = %s, want empty", groups.rows[child.Group.ID].ParentGroupID)
	}

	SetMembers(t, st, child.Group.ID, u3)
	if len(members.rows) != 1 {
		t.Fatalf("member count after SetMembers = %d, want 1", len(members.rows))
	}
	for _, m := range members.rows {
		if m.UserID != u3 || m.GroupID != child.Group.ID {
			t.Fatalf("unexpected remaining member: %+v", m)
		}
	}

	Delete(t, st, child.Group.ID)
	if _, exists := groups.rows[child.Group.ID]; exists {
		t.Fatal("child group still present after Delete")
	}
	if len(members.rows) != 0 {
		t.Fatalf("member count after Delete = %d, want 0", len(members.rows))
	}
}
