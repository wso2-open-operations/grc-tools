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
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
)

var trailTestCols = []string{
	"id", "actor_id", "audit_id", "control_id", "evidence_id", "action",
	"details", "created_by", "actor_user_type", "created_at",
}

// The actor must be joined on uuid = created_by. The backend only sends
// createdBy (the uuid), so actor_id is NULL; joining through it leaves
// actor_user_type NULL and external auditors render as bare uuids.
const trailJoinOnCreatedBy = "LEFT JOIN `user` u_actor ON u_actor.uuid = t.created_by"

func newTrailRepoMock(t *testing.T) (*auditTrailRepo, sqlmock.Sqlmock) {
	t.Helper()
	r, mock := newControlRepoMock(t)
	return &auditTrailRepo{db: r.db}, mock
}

func TestListAuditTrail_JoinsActorOnCreatedBy(t *testing.T) {
	repo, mock := newTrailRepoMock(t)
	now := time.Now()

	mock.ExpectQuery("SELECT COUNT").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(re(trailJoinOnCreatedBy)).
		WillReturnRows(sqlmock.NewRows(trailTestCols).
			AddRow(1, nil, 5, 7, nil, "REJECTED", nil, "ext-uuid", "EXTERNAL", now))

	got, total, err := repo.ListAuditTrail(context.Background(), 5, domain.TrailFilter{Scope: domain.ScopeAll}, 50, 0)
	if err != nil {
		t.Fatalf("ListAuditTrail: %v", err)
	}
	if total != 1 || len(got) != 1 {
		t.Fatalf("want 1 entry (total 1), got %d (total %d)", len(got), total)
	}
	if got[0].CreatedByUserType == nil || *got[0].CreatedByUserType != "EXTERNAL" {
		t.Errorf("CreatedByUserType = %v, want EXTERNAL", got[0].CreatedByUserType)
	}
	if got[0].CreatedBy == nil || *got[0].CreatedBy != "ext-uuid" {
		t.Errorf("CreatedBy = %v, want ext-uuid", got[0].CreatedBy)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestGetAuditTrailByID_JoinsActorOnCreatedBy(t *testing.T) {
	repo, mock := newTrailRepoMock(t)
	now := time.Now()

	mock.ExpectQuery(re(trailJoinOnCreatedBy)).
		WithArgs(int64(3)).
		WillReturnRows(sqlmock.NewRows(trailTestCols).
			AddRow(3, nil, 5, 7, nil, "REJECTED", nil, "ext-uuid", "EXTERNAL", now))

	got, err := repo.getAuditTrailByID(context.Background(), 3)
	if err != nil {
		t.Fatalf("getAuditTrailByID: %v", err)
	}
	if got.CreatedByUserType == nil || *got.CreatedByUserType != "EXTERNAL" {
		t.Errorf("CreatedByUserType = %v, want EXTERNAL", got.CreatedByUserType)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
