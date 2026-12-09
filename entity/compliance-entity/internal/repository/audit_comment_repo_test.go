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
)

var commentTestCols = []string{
	"id", "control_id", "author_id", "parent_comment_id", "content", "is_internal",
	"created_by", "author_user_type", "created_at", "updated_at",
}

// The author must be joined on uuid = created_by. The backend only sends
// createdBy (the uuid), so author_id is NULL; joining through it leaves
// author_user_type NULL and external auditors render as bare uuids.
const commentJoinOnCreatedBy = "LEFT JOIN `user` u_author ON u_author.uuid = c.created_by"

func newCommentRepoMock(t *testing.T) (*commentRepo, sqlmock.Sqlmock) {
	t.Helper()
	r, mock := newControlRepoMock(t)
	return &commentRepo{db: r.db}, mock
}

func TestListCommentsByControl_JoinsAuthorOnCreatedBy(t *testing.T) {
	repo, mock := newCommentRepoMock(t)
	now := time.Now()

	mock.ExpectQuery(re(commentJoinOnCreatedBy)).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows(commentTestCols).
			AddRow(1, 7, nil, nil, "hello", false, "ext-uuid", "EXTERNAL", now, now))

	got, err := repo.ListCommentsByControl(context.Background(), 7)
	if err != nil {
		t.Fatalf("ListCommentsByControl: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 comment, got %d", len(got))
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

func TestGetCommentByID_JoinsAuthorOnCreatedBy(t *testing.T) {
	repo, mock := newCommentRepoMock(t)
	now := time.Now()

	mock.ExpectQuery(re(commentJoinOnCreatedBy)).
		WithArgs(3).
		WillReturnRows(sqlmock.NewRows(commentTestCols).
			AddRow(3, 7, nil, nil, "hi", true, "ext-uuid", "EXTERNAL", now, now))

	got, err := repo.getCommentByID(context.Background(), 3)
	if err != nil {
		t.Fatalf("getCommentByID: %v", err)
	}
	if got.CreatedByUserType == nil || *got.CreatedByUserType != "EXTERNAL" {
		t.Errorf("CreatedByUserType = %v, want EXTERNAL", got.CreatedByUserType)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
