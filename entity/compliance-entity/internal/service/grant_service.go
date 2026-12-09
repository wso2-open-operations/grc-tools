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
	"strconv"
	"strings"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/repository"
)

// manageUsersPrivilege gates User Management: provisioning users and granting
// or revoking roles. A role carrying it may only ever be granted GLOBAL — see
// validateGrant.
const manageUsersPrivilege = "MANAGE_USERS"

// globalOnlyPrivileges are privileges whose platform-side handlers check them
// with the unscoped HasPrivilege/RequirePrivilege, not HasPrivilegeIn, on the
// assumption that they are never granted team-scoped (see control.go,
// comment.go, audit.go, review.go and reminder.go in the platform backend). A
// role carrying any of these may only ever be granted GLOBAL, so that
// assumption holds instead of being a comment nobody enforces.
var globalOnlyPrivileges = []string{
	manageUsersPrivilege,
	"AUDIT_MANAGE_CONTROLS",
	"AUDIT_UPDATE_AUDIT",
	// Org-wide review authority, checked unscoped in review.go. Keeps
	// grc-platform-audit-compliance-team GLOBAL-only.
	"AUDIT_REVIEW_EVIDENCE",
	// Framework management, including delete, is Compliance Admin at GLOBAL only.
	// The platform UI only sees the unioned privilege list, so this is what makes
	// "holds it" mean "holds it everywhere".
	"AUDIT_MANAGE_FRAMEWORKS",
}

// GrantService reads and writes role grants.
//
// Deliberately has no cached counterpart, unlike UserService. Grants are
// authorisation data on the revocation path: an admin who removes a grant must
// see it take effect on the caller's next request. A TTL cache here would mean
// "revoked within N minutes, on most replicas", which is not something that can
// be stated honestly in a security review.
type GrantService interface {
	GrantsForUserID(ctx context.Context, userID int) (domain.UserGrantsResponse, error)
	// GrantsForUserIDs batches GrantsForUserID for a page of users (the Admin
	// Console's user list), so embedding grants per row costs one query, not
	// one per row. Every id in userIDs is present in the result, even with an
	// empty (never nil) slice.
	GrantsForUserIDs(ctx context.Context, userIDs []int) (map[int][]domain.UserGrant, error)
	// GrantsForUserUUID also returns the caller's managed auditors (External
	// Auditor Admin), [] unless they hold an ACTIVE grant of that role.
	GrantsForUserUUID(ctx context.Context, uuid string) (domain.UserGrantsByUUIDResponse, error)
	CreateGrant(ctx context.Context, userID int, req domain.CreateUserGrantRequest) (domain.UserGrant, error)
	RevokeGrant(ctx context.Context, userID, grantID int, revokedBy string) error
	ListRoles(ctx context.Context) (domain.ListRolesResponse, error)
	CandidatesForPrivilege(ctx context.Context, privilegeName string, teamIDs []int) (domain.GrantCandidatesResponse, error)
	// GetManagedAuditors and SetManagedAuditors read and replace an External
	// Auditor Admin's managed set.
	GetManagedAuditors(ctx context.Context, adminUserID int) (domain.ManagedAuditorsResponse, error)
	SetManagedAuditors(ctx context.Context, adminUserID int, req domain.SetManagedAuditorsRequest) (domain.ManagedAuditorsResponse, error)
}

type grantService struct {
	repo repository.GrantRepository
}

// NewGrantService constructs a GrantService.
func NewGrantService(repo repository.GrantRepository) GrantService {
	return &grantService{repo: repo}
}

// scopesForModule lists the scope types a role of each module may be granted
// against. The role decides the module; the scope decides the breadth.
//
// SHARED roles are GLOBAL-only by construction: a role spanning both hubs has
// no single team table its scope could point at.
var scopesForModule = map[string][]string{
	domain.ModuleRisk:   {domain.ScopeGlobal, domain.ScopeRiskTeam},
	domain.ModuleAudit:  {domain.ScopeGlobal, domain.ScopeAuditTeam},
	domain.ModuleShared: {domain.ScopeGlobal},
}

func (s *grantService) GrantsForUserID(ctx context.Context, userID int) (domain.UserGrantsResponse, error) {
	if userID <= 0 {
		return domain.UserGrantsResponse{}, &apierror.ValidationError{Msg: "user id must be a positive integer"}
	}
	grants, err := s.repo.GrantsForUserID(ctx, userID)
	if err != nil {
		return domain.UserGrantsResponse{}, err
	}
	return domain.UserGrantsResponse{UserID: userID, Grants: orEmpty(grants)}, nil
}

func (s *grantService) GrantsForUserIDs(ctx context.Context, userIDs []int) (map[int][]domain.UserGrant, error) {
	byUser, err := s.repo.GrantsForUserIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[int][]domain.UserGrant, len(userIDs))
	for _, id := range userIDs {
		out[id] = orEmpty(byUser[id])
	}
	return out, nil
}

func (s *grantService) GrantsForUserUUID(ctx context.Context, uuid string) (domain.UserGrantsByUUIDResponse, error) {
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		return domain.UserGrantsByUUIDResponse{}, &apierror.ValidationError{Msg: "uuid is required"}
	}
	userID, userType, grants, err := s.repo.GrantsForUserUUID(ctx, uuid)
	if err != nil {
		return domain.UserGrantsByUUIDResponse{}, err
	}
	resp := domain.UserGrantsByUUIDResponse{
		UserGrantsResponse: domain.UserGrantsResponse{UserID: userID, UserType: userType, Grants: orEmpty(grants)},
		ManagedAuditors:    []domain.ManagedAuditor{},
	}
	// grants holds only ACTIVE grants of ACTIVE roles (grantSelect), so holding the
	// admin role here is exactly the "ACTIVE grant" condition — and a user without
	// it costs no extra query on this hot path.
	for _, g := range grants {
		if g.RoleName == domain.ExternalAuditorAdminRoleName {
			managed, err := s.repo.ManagedAuditors(ctx, userID)
			if err != nil {
				return domain.UserGrantsByUUIDResponse{}, err
			}
			resp.ManagedAuditors = managed
			break
		}
	}
	return resp, nil
}

// orEmpty guarantees a slice serialises as [] rather than null. A caller must
// be able to tell "this user holds no roles" from a malformed response, since
// holding no roles is a legitimate state here.
func orEmpty(g []domain.UserGrant) []domain.UserGrant {
	if g == nil {
		return []domain.UserGrant{}
	}
	return g
}

// CreateGrant validates a grant against the role's module before storing it.
//
// The database cannot enforce most of this: scope_id has no foreign key
// (it references two different tables depending on scope_type), and nothing in
// SQL relates a role's module to the scope kind chosen for it. The CHECK
// constraint only catches the GLOBAL/scope_id sentinel mismatch. Everything
// else is enforced here, which makes this the single place a bad grant can be
// stopped before it looks like real access in the table.
func (s *grantService) CreateGrant(ctx context.Context, userID int, req domain.CreateUserGrantRequest) (domain.UserGrant, error) {
	if userID <= 0 {
		return domain.UserGrant{}, &apierror.ValidationError{Msg: "user id must be a positive integer"}
	}
	if req.RoleID <= 0 {
		return domain.UserGrant{}, &apierror.ValidationError{Msg: "roleId is required"}
	}

	req.ScopeType = strings.ToUpper(strings.TrimSpace(req.ScopeType))
	if req.ScopeType == "" {
		return domain.UserGrant{}, &apierror.ValidationError{
			Msg: "scopeType is required (GLOBAL, RISK_TEAM, or AUDIT_TEAM)"}
	}

	role, err := s.repo.GetRoleByID(ctx, req.RoleID)
	if err != nil {
		return domain.UserGrant{}, err
	}
	if role.Status != "ACTIVE" {
		return domain.UserGrant{}, &apierror.ValidationError{
			Msg: "role " + role.RoleName + " is inactive and cannot be granted"}
	}

	if err := s.validateUserType(ctx, userID, role); err != nil {
		return domain.UserGrant{}, err
	}

	if err := s.validateScope(ctx, role, &req); err != nil {
		return domain.UserGrant{}, err
	}

	// Validate the managed set before anything is written. The target does not
	// hold the admin role yet (this grant is what gives it), so that check is
	// skipped here and enforced for PUT instead.
	if req.ManagedAuditorIDs != nil {
		if role.RoleName != domain.ExternalAuditorAdminRoleName {
			return domain.UserGrant{}, &apierror.ValidationError{
				Msg: "managedAuditorIds is only valid for " + domain.ExternalAuditorAdminRoleName}
		}
		ids, err := s.validateManagedAuditors(ctx, userID, req.ManagedAuditorIDs, nil)
		if err != nil {
			return domain.UserGrant{}, err
		}
		req.ManagedAuditorIDs = ids
	}

	grant, err := s.repo.CreateGrant(ctx, userID, req)
	if err != nil {
		return domain.UserGrant{}, err
	}
	return *grant, nil
}

// validateUserType enforces role.assignable_user_type: an INTERNAL-only role
// may never be granted to an EXTERNAL user. The other direction is
// deliberately open — an EXTERNAL-assignable role (currently only
// external-auditor) may be granted to an INTERNAL person too, since its
// authorisation is derived from control assignment (requireAssignedAuditor),
// not from the grantee's own identity type. This is the actual gate; a role
// picker that filters by this column client-side is a convenience on top,
// never a substitute for it.
func (s *grantService) validateUserType(ctx context.Context, userID int, role *domain.Role) error {
	if role.AssignableUserType == domain.UserTypeExternal {
		return nil
	}
	userType, err := s.repo.UserType(ctx, userID)
	if err != nil {
		return err
	}
	if userType != domain.UserTypeInternal {
		return &apierror.ValidationError{
			Msg: role.RoleName + " may only be granted to an INTERNAL user, and this user is " + userType}
	}
	return nil
}

// validateScope enforces the four rules the schema cannot, mutating req's
// ScopeID to the sentinel where required.
func (s *grantService) validateScope(ctx context.Context, role *domain.Role, req *domain.CreateUserGrantRequest) error {
	// 1. The scope kind must be one the role's module admits.
	allowed, ok := scopesForModule[role.Module]
	if !ok {
		return &apierror.ValidationError{Msg: "role has an unrecognised module: " + role.Module}
	}
	if !contains(allowed, req.ScopeType) {
		return &apierror.ValidationError{
			Msg: role.RoleName + " is a " + role.Module + " role and can only be granted " +
				strings.Join(allowed, " or ") + ", not " + req.ScopeType}
	}

	// 2. An EXTERNAL-assignable role is GLOBAL-only. Its effective scope is the
	// set of controls the person is assigned to (see requireAssignedAuditor in
	// the platform backend), so a team on it is inert data that nonetheless
	// reads as a real restriction wherever grants are displayed. GrantPicker
	// locks the scope picker for these roles; this is the enforcement, on the
	// same footing as validateUserType.
	if role.AssignableUserType == domain.UserTypeExternal && req.ScopeType != domain.ScopeGlobal {
		return &apierror.ValidationError{
			Msg: role.RoleName + " may only be granted GLOBAL: its scope comes from the controls " +
				"assigned to the person, not from a team"}
	}

	// 3. Some privileges are never handed out scoped — see globalOnlyPrivileges.
	// For MANAGE_USERS specifically: a register-scoped admin granting roles
	// would need the escalation rule that a grantor may not exceed their own
	// privileges in that scope — subtle, and silent when wrong — so it is
	// deliberately not permitted yet. Relaxing this later needs no schema change.
	if req.ScopeType != domain.ScopeGlobal {
		for _, priv := range globalOnlyPrivileges {
			carries, err := s.repo.RoleCarriesPrivilege(ctx, role.ID, priv)
			if err != nil {
				return err
			}
			if carries {
				return &apierror.ValidationError{
					Msg: role.RoleName + " carries " + priv +
						" and may only be granted GLOBAL"}
			}
		}
	}

	// 4. The scope must exist. GLOBAL is a wildcard and takes the sentinel;
	// anything else must name a live team, since scope_id has no FK to enforce it.
	if req.ScopeType == domain.ScopeGlobal {
		req.ScopeID = domain.GlobalScopeID
		return nil
	}
	if req.ScopeID <= 0 {
		return &apierror.ValidationError{Msg: "scopeId is required when scopeType is " + req.ScopeType}
	}
	exists, err := s.repo.TeamExists(ctx, req.ScopeType, req.ScopeID)
	if err != nil {
		return err
	}
	if !exists {
		return &apierror.ValidationError{Msg: "no active team found for the given scopeId"}
	}
	return nil
}

func (s *grantService) RevokeGrant(ctx context.Context, userID, grantID int, revokedBy string) error {
	if userID <= 0 {
		return &apierror.ValidationError{Msg: "user id must be a positive integer"}
	}
	if grantID <= 0 {
		return &apierror.ValidationError{Msg: "grant id must be a positive integer"}
	}
	revokedBy = strings.TrimSpace(revokedBy)
	if revokedBy == "" {
		return &apierror.ValidationError{Msg: "revokedBy is required"}
	}
	return s.repo.RevokeGrant(ctx, userID, grantID, revokedBy)
}

func (s *grantService) ListRoles(ctx context.Context) (domain.ListRolesResponse, error) {
	roles, err := s.repo.ListRoles(ctx)
	if err != nil {
		return domain.ListRolesResponse{}, err
	}
	if roles == nil {
		roles = []domain.Role{}
	}

	globalOnlyRoleIDs, err := s.repo.RolesCarryingAnyPrivilege(ctx, globalOnlyPrivileges)
	if err != nil {
		return domain.ListRolesResponse{}, err
	}
	for i := range roles {
		roles[i].GlobalOnly = roles[i].Module == domain.ModuleShared ||
			roles[i].AssignableUserType == domain.UserTypeExternal ||
			globalOnlyRoleIDs[roles[i].ID]
	}
	return domain.ListRolesResponse{Roles: roles}, nil
}

func (s *grantService) CandidatesForPrivilege(ctx context.Context, privilegeName string, teamIDs []int) (domain.GrantCandidatesResponse, error) {
	privilegeName = strings.TrimSpace(privilegeName)
	if privilegeName == "" {
		return domain.GrantCandidatesResponse{}, &apierror.ValidationError{Msg: "privilege is required"}
	}
	candidates, err := s.repo.CandidatesForPrivilege(ctx, privilegeName, teamIDs)
	if err != nil {
		return domain.GrantCandidatesResponse{}, err
	}
	if candidates == nil {
		candidates = []domain.GrantCandidate{}
	}
	return domain.GrantCandidatesResponse{Candidates: candidates}, nil
}

// GetManagedAuditors returns the stored managed set. It does not check that the
// user exists or still holds the admin role: any id may be asked about, and one
// with no stored members simply has an empty set.
func (s *grantService) GetManagedAuditors(ctx context.Context, adminUserID int) (domain.ManagedAuditorsResponse, error) {
	if adminUserID <= 0 {
		return domain.ManagedAuditorsResponse{}, &apierror.ValidationError{Msg: "user id must be a positive integer"}
	}
	auditors, err := s.repo.ManagedAuditors(ctx, adminUserID)
	if err != nil {
		return domain.ManagedAuditorsResponse{}, err
	}
	return domain.ManagedAuditorsResponse{Auditors: orEmptyAuditors(auditors)}, nil
}

// SetManagedAuditors replaces the admin's whole managed set. The target must
// hold an ACTIVE External Auditor Admin grant; an empty list clears the set.
func (s *grantService) SetManagedAuditors(ctx context.Context, adminUserID int, req domain.SetManagedAuditorsRequest) (domain.ManagedAuditorsResponse, error) {
	if adminUserID <= 0 {
		return domain.ManagedAuditorsResponse{}, &apierror.ValidationError{Msg: "user id must be a positive integer"}
	}
	req.UpdatedBy = strings.TrimSpace(req.UpdatedBy)
	if req.UpdatedBy == "" {
		return domain.ManagedAuditorsResponse{}, &apierror.ValidationError{Msg: "updatedBy is required"}
	}
	holders, err := s.repo.ActiveRoleHolders(ctx, domain.ExternalAuditorAdminRoleName, []int{adminUserID})
	if err != nil {
		return domain.ManagedAuditorsResponse{}, err
	}
	if !holders[adminUserID] {
		return domain.ManagedAuditorsResponse{}, &apierror.ValidationError{
			Msg: "user does not hold an active " + domain.ExternalAuditorAdminRoleName + " grant"}
	}
	// Members already stored are kept as they are: they may have drifted out of
	// the rules since being added (lost the auditor grant, been deactivated, been
	// made an admin), and resending the list must not fail because of that. Only
	// newly added members are held to the full rules.
	stored, err := s.repo.ManagedAuditors(ctx, adminUserID)
	if err != nil {
		return domain.ManagedAuditorsResponse{}, err
	}
	existing := make(map[int]bool, len(stored))
	for _, m := range stored {
		existing[m.ID] = true
	}
	ids, err := s.validateManagedAuditors(ctx, adminUserID, req.AuditorIDs, existing)
	if err != nil {
		return domain.ManagedAuditorsResponse{}, err
	}
	if err := s.repo.ReplaceManagedAuditors(ctx, adminUserID, ids, req.UpdatedBy); err != nil {
		return domain.ManagedAuditorsResponse{}, err
	}
	return s.GetManagedAuditors(ctx, adminUserID)
}

// validateManagedAuditors checks a proposed managed set and returns it
// de-duplicated, in first-seen order. Every member must be an ACTIVE EXTERNAL
// user holding the external-auditor role, not the admin themself, and not
// themselves an External Auditor Admin (no nesting: the scope predicate only
// follows one level). The admin's own standing is the caller's concern. Ids in
// existing (already stored) are only checked for being positive and not the
// admin; the standing rules apply to new members only.
func (s *grantService) validateManagedAuditors(ctx context.Context, adminUserID int, ids []int, existing map[int]bool) ([]int, error) {
	out := make([]int, 0, len(ids))
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, &apierror.ValidationError{Msg: "auditorIds must be positive integers"}
		}
		if id == adminUserID {
			return nil, &apierror.ValidationError{Msg: "an admin cannot manage themself"}
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	toCheck := make([]int, 0, len(out))
	for _, id := range out {
		if !existing[id] {
			toCheck = append(toCheck, id)
		}
	}
	if len(toCheck) == 0 {
		return out, nil
	}

	briefs, err := s.repo.UserBriefs(ctx, toCheck)
	if err != nil {
		return nil, err
	}
	auditors, err := s.repo.ActiveRoleHolders(ctx, domain.ExternalAuditorRoleName, toCheck)
	if err != nil {
		return nil, err
	}
	admins, err := s.repo.ActiveRoleHolders(ctx, domain.ExternalAuditorAdminRoleName, toCheck)
	if err != nil {
		return nil, err
	}
	for _, id := range toCheck {
		b, ok := briefs[id]
		switch {
		case !ok:
			return nil, &apierror.ValidationError{Msg: "managed auditor " + strconv.Itoa(id) + " does not exist"}
		case b.UserType != domain.UserTypeExternal:
			return nil, &apierror.ValidationError{Msg: "managed auditor " + strconv.Itoa(id) + " must be an EXTERNAL user"}
		case b.Status != "ACTIVE":
			return nil, &apierror.ValidationError{Msg: "managed auditor " + strconv.Itoa(id) + " is not an active user"}
		case !auditors[id]:
			return nil, &apierror.ValidationError{
				Msg: "managed auditor " + strconv.Itoa(id) + " does not hold an active " + domain.ExternalAuditorRoleName + " grant"}
		case admins[id]:
			return nil, &apierror.ValidationError{
				Msg: "managed auditor " + strconv.Itoa(id) + " is itself an " + domain.ExternalAuditorAdminRoleName + " and cannot be managed"}
		}
	}
	return out, nil
}

func orEmptyAuditors(a []domain.ManagedAuditor) []domain.ManagedAuditor {
	if a == nil {
		return []domain.ManagedAuditor{}
	}
	return a
}

func contains(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}
