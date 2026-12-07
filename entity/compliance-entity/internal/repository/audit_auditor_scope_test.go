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

package repository

import (
	"context"
	"reflect"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
)

func TestAssignedAuditorPredicate(t *testing.T) {
	pred, args := assignedAuditorPredicate("c", 42)
	if !reflect.DeepEqual(args, []any{42, 42}) {
		t.Fatalf("args = %v, want [42 42]", args)
	}
	if got := strings.Count(pred, "?"); got != len(args) {
		t.Fatalf("placeholders = %d, args = %d", got, len(args))
	}
	for _, want := range []string{
		"(c.auditor_id = ? OR c.auditor_id IN (",
		"FROM audit_auditor_admin_member m WHERE m.admin_user_id = ?",
		"g.user_id = m.admin_user_id AND g.status = 'ACTIVE' AND r.status = 'ACTIVE'",
		"r.role_name = '" + domain.ExternalAuditorAdminRoleName + "'",
	} {
		if !strings.Contains(pred, want) {
			t.Errorf("predicate missing %q:\n%s", want, pred)
		}
	}
	if strings.Count(pred, "(") != strings.Count(pred, ")") {
		t.Errorf("unbalanced parentheses:\n%s", pred)
	}
}

// Every ScopeAssigned branch, and the ScopeTeam "anything they audit" term,
// must use the shared predicate so an External Auditor Admin sees the same rows
// everywhere. A branch that kept a bare "auditor_id = ?" would silently hide
// managed auditors' work on that screen.
func TestScopeBranchesUseSharedAuditorPredicate(t *testing.T) {
	pred, predArgs := assignedAuditorPredicate("c", 7)
	dash := &dashboardRepo{}

	branches := map[string]func() (string, []any){
		"control":   func() (string, []any) { return controlScopeWhere(domain.ScopeAssigned, 7, nil) },
		"trail":     func() (string, []any) { return auditTrailScopeWhere(domain.ScopeAssigned, 7, nil) },
		"dashboard": func() (string, []any) { return dash.scopeWhere(domain.ScopeAssigned, 7, nil) },
		"framework": func() (string, []any) { return frameworkScopeWhere(domain.ScopeAssigned, 7, nil) },
		"product":   func() (string, []any) { return productScopeWhere(domain.ScopeAssigned, 7, nil) },
		"audit":     func() (string, []any) { return auditScopeWhere(domain.ScopeAssigned, 7, nil) },
	}
	for name, f := range branches {
		t.Run(name, func(t *testing.T) {
			sql, args := f()
			if !strings.Contains(sql, pred) {
				t.Errorf("does not embed the shared predicate:\n%s", sql)
			}
			if !reflect.DeepEqual(args, predArgs) {
				t.Errorf("args = %v, want %v", args, predArgs)
			}
		})
	}

	team := map[string]func() (string, []any){
		"control": func() (string, []any) { return controlScopeWhere(domain.ScopeTeam, 7, []int{3}) },
		"dashboard": func() (string, []any) {
			return dash.scopeWhere(domain.ScopeTeam, 7, []int{3})
		},
	}
	for name, f := range team {
		t.Run("team/"+name, func(t *testing.T) {
			sql, args := f()
			if !strings.Contains(sql, pred) {
				t.Errorf("team scope does not embed the shared predicate:\n%s", sql)
			}
			if want := []any{3, 7, 7, 7}; !reflect.DeepEqual(args, want) {
				t.Errorf("args = %v, want %v", args, want)
			}
			if got := strings.Count(sql, "?"); got != len(args) {
				t.Errorf("placeholders = %d, args = %d", got, len(args))
			}
		})
	}
}

// Revoking the last ACTIVE admin grant clears the managed set in the same
// transaction; revoking a different role touches nothing else.
func TestRevokeGrant_ClearsManagedAuditorsWithLastAdminGrant(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := &grantRepo{db: db}

	mock.ExpectBegin()
	mock.ExpectExec(re("UPDATE user_role_grant SET status = 'INACTIVE'")).WithArgs("by", 5, 9).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(re("SELECT r.role_name FROM user_role_grant g")).WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"role_name"}).AddRow(domain.ExternalAuditorAdminRoleName))
	mock.ExpectQuery(re("SELECT DISTINCT g.user_id")).WithArgs(domain.ExternalAuditorAdminRoleName, 9).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
	mock.ExpectExec(re("DELETE FROM audit_auditor_admin_member WHERE admin_user_id = ?")).WithArgs(9).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	if err := repo.RevokeGrant(context.Background(), 9, 5, "by"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRevokeGrant_KeepsManagedAuditorsWhileAnotherAdminGrantRemains(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := &grantRepo{db: db}

	mock.ExpectBegin()
	mock.ExpectExec(re("UPDATE user_role_grant")).WithArgs("by", 5, 9).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(re("SELECT r.role_name")).WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"role_name"}).AddRow(domain.ExternalAuditorAdminRoleName))
	mock.ExpectQuery(re("SELECT DISTINCT g.user_id")).WithArgs(domain.ExternalAuditorAdminRoleName, 9).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(9))
	mock.ExpectCommit()

	if err := repo.RevokeGrant(context.Background(), 9, 5, "by"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRevokeGrant_OtherRoleLeavesManagedAuditors(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := &grantRepo{db: db}

	mock.ExpectBegin()
	mock.ExpectExec(re("UPDATE user_role_grant")).WithArgs("by", 5, 9).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(re("SELECT r.role_name")).WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"role_name"}).AddRow("grc-platform-risk-owner"))
	mock.ExpectCommit()

	if err := repo.RevokeGrant(context.Background(), 9, 5, "by"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
