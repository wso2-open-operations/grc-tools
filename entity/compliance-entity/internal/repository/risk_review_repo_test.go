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
	"errors"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
)

func newRiskReviewRepoMock(t *testing.T) (*riskReviewRepo, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return &riskReviewRepo{db: db}, mock
}

func reviewClaimReq() domain.ClaimRiskReviewCompletionRequest {
	return domain.ClaimRiskReviewCompletionRequest{
		SourceRegisterID: 3, RiskYear: 2026, RiskQuarter: "Q4", CreatedBy: "7c1e-uuid",
	}
}

// The first click wins: the insert succeeds and only its id comes back. No
// read-back is expected — sqlmock fails the test if one runs, because a failing
// read after the committed insert would strand the claim.
func TestClaimRiskReviewCompletion_Wins(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	mock.ExpectExec(re("INSERT INTO risk_review_completion")).
		WithArgs(3, 2026, "Q4", "7c1e-uuid").
		WillReturnResult(sqlmock.NewResult(9, 1))

	id, claimed, existing, err := repo.ClaimRiskReviewCompletion(context.Background(), reviewClaimReq())
	if err != nil || !claimed || id != 9 || existing != nil {
		t.Fatalf("got id=%d claimed=%v existing=%v err=%v, want 9/true/nil/nil", id, claimed, existing, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// The second click loses: that is claimed=false with the existing row — who
// completed it — and not an error.
func TestClaimRiskReviewCompletion_AlreadyCompleted(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	when := time.Date(2027, 1, 5, 9, 15, 0, 0, time.UTC)
	mock.ExpectExec(re("INSERT INTO risk_review_completion")).
		WillReturnError(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry"})
	mock.ExpectQuery(re("FROM risk_review_completion")).
		WithArgs(3, 2026, "Q4").
		WillReturnRows(sqlmock.NewRows([]string{"id", "source_register_id", "risk_year", "risk_quarter", "created_by", "created_at"}).
			AddRow(4, 3, 2026, "Q4", "first-uuid", when))

	id, claimed, existing, err := repo.ClaimRiskReviewCompletion(context.Background(), reviewClaimReq())
	if err != nil {
		t.Fatalf("duplicate key must not be an error, got %v", err)
	}
	if claimed || id != 0 {
		t.Fatalf("claimed=%v id=%d, want false/0", claimed, id)
	}
	if existing == nil || existing.CreatedBy != "first-uuid" || !existing.CreatedOn.Equal(when) {
		t.Fatalf("existing = %+v, want the first completion", existing)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A row released between the duplicate-key error and the read-back (its send
// failed) is a conflict to retry, not a nil completion the caller dereferences.
func TestClaimRiskReviewCompletion_ReleasedInBetween(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	mock.ExpectExec(re("INSERT INTO risk_review_completion")).
		WillReturnError(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry"})
	mock.ExpectQuery(re("FROM risk_review_completion")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "source_register_id", "risk_year", "risk_quarter", "created_by", "created_at"}))

	_, claimed, existing, err := repo.ClaimRiskReviewCompletion(context.Background(), reviewClaimReq())
	var conflict *apierror.ConflictError
	if claimed || existing != nil || !errors.As(err, &conflict) {
		t.Fatalf("claimed=%v existing=%v err=%v, want ConflictError", claimed, existing, err)
	}
}

func TestClaimRiskReviewCompletion_UnknownRegister(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	mock.ExpectExec(re("INSERT INTO risk_review_completion")).
		WillReturnError(&mysql.MySQLError{Number: 1452, Message: "Cannot add or update a child row"})

	_, claimed, _, err := repo.ClaimRiskReviewCompletion(context.Background(), reviewClaimReq())
	var notFound *apierror.NotFoundError
	if claimed || !errors.As(err, &notFound) {
		t.Fatalf("claimed=%v err=%v, want NotFoundError", claimed, err)
	}
}

func TestReleaseRiskReviewCompletion(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	mock.ExpectExec(re("DELETE FROM risk_review_completion WHERE id = ?")).
		WithArgs(int64(9)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.ReleaseRiskReviewCompletion(context.Background(), 9); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// With no year/quarter the query is by register only; with them, both filters
// are bound in order.
func TestListRiskReviewCompletions_Filters(t *testing.T) {
	cols := []string{"id", "source_register_id", "risk_year", "risk_quarter", "created_by", "created_at"}
	now := time.Now()

	repo, mock := newRiskReviewRepoMock(t)
	mock.ExpectQuery(re("WHERE source_register_id = ? ORDER BY")).
		WithArgs(3).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(1, 3, 2026, "Q3", "u", now).AddRow(2, 3, 2026, "Q4", "u", now))
	got, err := repo.ListRiskReviewCompletions(context.Background(), 3, 0, "")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d err=%v, want 2", len(got), err)
	}

	repo, mock = newRiskReviewRepoMock(t)
	mock.ExpectQuery(re("AND risk_year = ? AND risk_quarter = ?")).
		WithArgs(3, 2026, "Q4").
		WillReturnRows(sqlmock.NewRows(cols).AddRow(2, 3, 2026, "Q4", "u", now))
	got, err = repo.ListRiskReviewCompletions(context.Background(), 3, 2026, "Q4")
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d err=%v, want 1", len(got), err)
	}
}

// The window arguments reach the query in the order its placeholders appear
// (from, to, import marker, from, register), and a risk with no approver and no earlier score
// scans to nils rather than zero values that would print as rating 0.
func TestListQuarterlyReassessments_ArgsAndNulls(t *testing.T) {
	repo, mock := newRiskReviewRepoMock(t)
	cols := []string{
		"id", "risk_code", "risk_title", "risk_description", "impact_description",
		"owner_id", "owner_uuid", "assigner_id", "assigner_uuid", "mgr_id", "mgr_uuid",
		"assessed_on", "next", "progress", "assessed_by",
		"prev_rating", "prev_level", "new_rating", "new_level",
	}
	when := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	mock.ExpectQuery(re("FROM risk r")).
		WithArgs("2026-10-01", "2027-01-01", "risk-sheet-migration", "2026-10-01", "risk-sheet-migration", 3).
		WillReturnRows(sqlmock.NewRows(cols).
			AddRow(11, "2026-ASG-Q1-001", "Open S3", "desc", "impact", 5, "o-uuid", 6, "a-uuid", 8, "m-uuid",
				when, "2027-03-01", "mitigated", "a@x", 9, "HIGH", 4, "MEDIUM").
			AddRow(12, "2026-ASG-Q2-004", "Old lib", "", "", 5, "o-uuid", 6, "a-uuid", nil, nil,
				when, "2027-02-01", "n/a", "a@x", nil, nil, 2, "LOW"))

	got, err := repo.ListQuarterlyReassessments(context.Background(), 3, "2026-10-01", "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
	a, b := got[0], got[1]
	if a.ManagementApproverID == nil || *a.ManagementApproverID != 8 || *a.ManagementApproverUUID != "m-uuid" ||
		*a.PreviousRating != 9 || *a.PreviousLevel != "HIGH" || a.NewRating != 4 || a.NextReassessmentDate != "2027-03-01" {
		t.Fatalf("first row mis-scanned: %+v", a)
	}
	if b.ManagementApproverID != nil || b.ManagementApproverUUID != nil || b.PreviousRating != nil || b.PreviousLevel != nil {
		t.Fatalf("second row must carry nils, got %+v", b)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// An imported (migrated) risk's synthetic assessment must not count as a
// reassessment: the query excludes the import marker from the window, and keeps
// it for the previous rating. Pinned on the SQL text, since sqlmock cannot run it.
func TestQuarterlyReassessmentsQuery_ExcludesImportedAssessments(t *testing.T) {
	q := quarterlyReassessmentsQuery
	window := q[:strings.Index(q, "JOIN risk_score ns")]
	if !strings.Contains(window, "ra.assessed_by <> ?") {
		t.Fatal("the in-window subquery must exclude the import marker")
	}
	previous := q[strings.Index(q, "LEFT JOIN risk_score ps"):strings.Index(q, "JOIN `user` ou")]
	// A risk imported and reassessed in the same quarter has its marker INSIDE
	// the window; the previous rating must still be taken from it, not fall back
	// to the gross score.
	if !strings.Contains(previous, "rb.assessed_by = ? AND rb.created_at < la.created_at") {
		t.Fatal("the previous-rating subquery must still see imported assessments made earlier in the window")
	}
	if importedAssessmentMarker != "risk-sheet-migration" {
		t.Fatalf("marker = %q", importedAssessmentMarker)
	}
}
