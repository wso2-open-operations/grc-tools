// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/repository"
)

// fakeGrantRepo is an in-memory GrantRepository for the managed-auditor rules.
// Embedding the interface leaves unused methods nil, so a stray call panics
// loudly instead of silently passing.
type fakeGrantRepo struct {
	repository.GrantRepository

	roles   map[int]*domain.Role
	users   map[int]domain.UserBrief
	holders map[string]map[int]bool // role name -> user ids holding it ACTIVE
	grants  []domain.UserGrant      // returned by GrantsForUserUUID
	managed []domain.ManagedAuditor

	created  *domain.CreateUserGrantRequest
	replaced *[]int
	replBy   string
}

func (f *fakeGrantRepo) GetRoleByID(_ context.Context, id int) (*domain.Role, error) {
	return f.roles[id], nil
}
func (f *fakeGrantRepo) UserType(_ context.Context, id int) (string, error) {
	return f.users[id].UserType, nil
}
func (f *fakeGrantRepo) CreateGrant(_ context.Context, _ int, req domain.CreateUserGrantRequest) (*domain.UserGrant, error) {
	f.created = &req
	return &domain.UserGrant{ID: 1, RoleID: req.RoleID}, nil
}
func (f *fakeGrantRepo) UserBriefs(_ context.Context, ids []int) (map[int]domain.UserBrief, error) {
	out := map[int]domain.UserBrief{}
	for _, id := range ids {
		if b, ok := f.users[id]; ok {
			out[id] = b
		}
	}
	return out, nil
}
func (f *fakeGrantRepo) ActiveRoleHolders(_ context.Context, role string, ids []int) (map[int]bool, error) {
	out := map[int]bool{}
	for _, id := range ids {
		if f.holders[role][id] {
			out[id] = true
		}
	}
	return out, nil
}
func (f *fakeGrantRepo) ReplaceManagedAuditors(_ context.Context, _ int, ids []int, by string) error {
	f.replaced, f.replBy = &ids, by
	return nil
}
func (f *fakeGrantRepo) ManagedAuditors(context.Context, int) ([]domain.ManagedAuditor, error) {
	return f.managed, nil
}
func (f *fakeGrantRepo) GrantsForUserUUID(context.Context, string) (int, string, []domain.UserGrant, error) {
	return 10, domain.UserTypeExternal, f.grants, nil
}

const (
	adminRoleID   = 1
	auditorRoleID = 2
	adminUserID   = 10
)

func newFakeGrantRepo() *fakeGrantRepo {
	return &fakeGrantRepo{
		roles: map[int]*domain.Role{
			adminRoleID: {ID: adminRoleID, RoleName: domain.ExternalAuditorAdminRoleName, Module: domain.ModuleAudit,
				AssignableUserType: domain.UserTypeExternal, Status: "ACTIVE"},
			auditorRoleID: {ID: auditorRoleID, RoleName: domain.ExternalAuditorRoleName, Module: domain.ModuleAudit,
				AssignableUserType: domain.UserTypeExternal, Status: "ACTIVE"},
		},
		users: map[int]domain.UserBrief{
			adminUserID: {UserType: domain.UserTypeExternal, Status: "ACTIVE"},
			11:          {UserType: domain.UserTypeExternal, Status: "ACTIVE"},
			12:          {UserType: domain.UserTypeExternal, Status: "ACTIVE"},
			13:          {UserType: domain.UserTypeInternal, Status: "ACTIVE"},
			14:          {UserType: domain.UserTypeExternal, Status: "INACTIVE"},
			15:          {UserType: domain.UserTypeExternal, Status: "ACTIVE"}, // no auditor role
			16:          {UserType: domain.UserTypeExternal, Status: "ACTIVE"}, // itself an admin
		},
		holders: map[string]map[int]bool{
			domain.ExternalAuditorRoleName:      {11: true, 12: true, 13: true, 14: true, 16: true},
			domain.ExternalAuditorAdminRoleName: {adminUserID: true, 16: true},
		},
	}
}

func isValidationErr(err error) bool {
	var ve *apierror.ValidationError
	return errors.As(err, &ve)
}

func TestSetManagedAuditors_Rules(t *testing.T) {
	cases := []struct {
		name    string
		admin   int
		ids     []int
		by      string
		wantErr bool
		wantIDs []int
	}{
		{"valid, deduped", adminUserID, []int{11, 12, 11}, "u", false, []int{11, 12}},
		{"empty clears", adminUserID, []int{}, "u", false, []int{}},
		{"nil clears", adminUserID, nil, "u", false, []int{}},
		{"updatedBy required", adminUserID, []int{11}, " ", true, nil},
		{"target must hold admin role", 11, []int{12}, "u", true, nil},
		{"self", adminUserID, []int{adminUserID}, "u", true, nil},
		{"non-positive id", adminUserID, []int{0}, "u", true, nil},
		{"unknown user", adminUserID, []int{99}, "u", true, nil},
		{"internal user", adminUserID, []int{13}, "u", true, nil},
		{"inactive user", adminUserID, []int{14}, "u", true, nil},
		{"lacks external-auditor role", adminUserID, []int{15}, "u", true, nil},
		{"nested admin", adminUserID, []int{16}, "u", true, nil},
		{"one bad member rejects all", adminUserID, []int{11, 15}, "u", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeGrantRepo()
			svc := NewGrantService(repo)
			_, err := svc.SetManagedAuditors(context.Background(), tc.admin,
				domain.SetManagedAuditorsRequest{AuditorIDs: tc.ids, UpdatedBy: tc.by})
			if tc.wantErr {
				if !isValidationErr(err) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
				if repo.replaced != nil {
					t.Fatal("a rejected request must not reach the repository")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if repo.replaced == nil || len(*repo.replaced) != len(tc.wantIDs) {
				t.Fatalf("replaced = %v, want %v", repo.replaced, tc.wantIDs)
			}
			for i, id := range tc.wantIDs {
				if (*repo.replaced)[i] != id {
					t.Fatalf("replaced = %v, want %v", *repo.replaced, tc.wantIDs)
				}
			}
			if repo.replBy != "u" {
				t.Fatalf("updatedBy = %q", repo.replBy)
			}
		})
	}
}

func TestSetManagedAuditors_ResponseIsNeverNull(t *testing.T) {
	svc := NewGrantService(newFakeGrantRepo())
	resp, err := svc.SetManagedAuditors(context.Background(), adminUserID,
		domain.SetManagedAuditorsRequest{UpdatedBy: "u"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Auditors == nil {
		t.Fatal("Auditors must serialise as [], not null")
	}
}

func TestCreateGrant_ManagedAuditorIDs(t *testing.T) {
	t.Run("valid set is validated, deduped and passed to the repo", func(t *testing.T) {
		repo := newFakeGrantRepo()
		_, err := NewGrantService(repo).CreateGrant(context.Background(), adminUserID, domain.CreateUserGrantRequest{
			RoleID: adminRoleID, ScopeType: domain.ScopeGlobal, CreatedBy: "u", ManagedAuditorIDs: []int{11, 11, 12}})
		if err != nil {
			t.Fatal(err)
		}
		if repo.created == nil || len(repo.created.ManagedAuditorIDs) != 2 {
			t.Fatalf("created = %+v", repo.created)
		}
	})
	t.Run("rejected for any other role", func(t *testing.T) {
		repo := newFakeGrantRepo()
		_, err := NewGrantService(repo).CreateGrant(context.Background(), adminUserID, domain.CreateUserGrantRequest{
			RoleID: auditorRoleID, ScopeType: domain.ScopeGlobal, CreatedBy: "u", ManagedAuditorIDs: []int{11}})
		if !isValidationErr(err) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
		if repo.created != nil {
			t.Fatal("grant must not be inserted")
		}
	})
	t.Run("invalid member blocks the grant", func(t *testing.T) {
		repo := newFakeGrantRepo()
		_, err := NewGrantService(repo).CreateGrant(context.Background(), adminUserID, domain.CreateUserGrantRequest{
			RoleID: adminRoleID, ScopeType: domain.ScopeGlobal, CreatedBy: "u", ManagedAuditorIDs: []int{15}})
		if !isValidationErr(err) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
		if repo.created != nil {
			t.Fatal("grant must not be inserted when a member is invalid")
		}
	})
	t.Run("omitted leaves the set untouched", func(t *testing.T) {
		repo := newFakeGrantRepo()
		_, err := NewGrantService(repo).CreateGrant(context.Background(), adminUserID, domain.CreateUserGrantRequest{
			RoleID: adminRoleID, ScopeType: domain.ScopeGlobal, CreatedBy: "u"})
		if err != nil {
			t.Fatal(err)
		}
		if repo.created.ManagedAuditorIDs != nil {
			t.Fatal("nil must stay nil so the repo does not replace the set")
		}
	})
}

func TestGrantsForUserUUID_ManagedAuditors(t *testing.T) {
	managed := []domain.ManagedAuditor{{ID: 11, UUID: "u-11"}}

	t.Run("admin role held: populated", func(t *testing.T) {
		repo := newFakeGrantRepo()
		repo.grants = []domain.UserGrant{{RoleName: domain.ExternalAuditorAdminRoleName}}
		repo.managed = managed
		resp, err := NewGrantService(repo).GrantsForUserUUID(context.Background(), "x")
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.ManagedAuditors) != 1 || resp.ManagedAuditors[0].ID != 11 {
			t.Fatalf("managed = %v", resp.ManagedAuditors)
		}
	})
	t.Run("no admin grant: empty even if stale rows exist", func(t *testing.T) {
		repo := newFakeGrantRepo()
		repo.grants = []domain.UserGrant{{RoleName: domain.ExternalAuditorRoleName}}
		repo.managed = managed
		resp, err := NewGrantService(repo).GrantsForUserUUID(context.Background(), "x")
		if err != nil {
			t.Fatal(err)
		}
		if resp.ManagedAuditors == nil || len(resp.ManagedAuditors) != 0 {
			t.Fatalf("managed = %#v, want empty non-nil", resp.ManagedAuditors)
		}
	})
}

// A stored member that has since drifted out of the rules (here: user 15 has no
// auditor role, 16 became an admin) must not make a resend of the list fail,
// while a new member that breaks the rules is still rejected.
func TestSetManagedAuditors_StoredMembersAreTolerated(t *testing.T) {
	repo := newFakeGrantRepo()
	repo.managed = []domain.ManagedAuditor{{ID: 15}, {ID: 16}}
	svc := NewGrantService(repo)

	if _, err := svc.SetManagedAuditors(context.Background(), adminUserID,
		domain.SetManagedAuditorsRequest{AuditorIDs: []int{15, 16, 11}, UpdatedBy: "u"}); err != nil {
		t.Fatalf("resending stored members plus a valid new one: %v", err)
	}

	repo = newFakeGrantRepo()
	repo.managed = []domain.ManagedAuditor{{ID: 15}}
	_, err := NewGrantService(repo).SetManagedAuditors(context.Background(), adminUserID,
		domain.SetManagedAuditorsRequest{AuditorIDs: []int{15, 14}, UpdatedBy: "u"})
	if !isValidationErr(err) {
		t.Fatalf("new inactive member 14: err = %v, want ValidationError", err)
	}
}
