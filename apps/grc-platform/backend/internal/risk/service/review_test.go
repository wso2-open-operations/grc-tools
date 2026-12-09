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
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
)

// stubReviewRepo serves canned completions and rows, and records what was read —
// the status tests assert the report is NOT read where it cannot matter.
type stubReviewRepo struct {
	completions map[string]model.ReviewCompletion // keyed "2026-Q4"
	rows        map[string]int                    // reassessed count by from-date
	listedRows  []string
	claims      int
	gotYear     int
	gotQuarter  string
}

func (s *stubReviewRepo) ListReassessed(_ context.Context, _ int, from, _ string) ([]model.QuarterlyReassessment, error) {
	s.listedRows = append(s.listedRows, from)
	return make([]model.QuarterlyReassessment, s.rows[from]), nil
}
func (s *stubReviewRepo) ListCompletions(_ context.Context, _ int, year int, quarter string) ([]model.ReviewCompletion, error) {
	if c, ok := s.completions[strconv.Itoa(year)+"-"+quarter]; ok {
		return []model.ReviewCompletion{c}, nil
	}
	return nil, nil
}
func (s *stubReviewRepo) Claim(_ context.Context, _ int, year int, quarter, _ string) (bool, int64, *model.ReviewCompletion, error) {
	s.claims++
	s.gotYear, s.gotQuarter = year, quarter
	return true, 7, nil, nil
}
func (s *stubReviewRepo) Release(context.Context, int64) error { return nil }

var dec8 = time.Date(2026, time.December, 8, 10, 0, 0, 0, time.UTC)

func statusOf(t *testing.T, repo *stubReviewRepo, now time.Time) map[string]model.ReviewQuarterStatus {
	t.Helper()
	got, err := NewReviewService(repo).Status(context.Background(), 3, now)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.ReviewQuarterStatus{}
	for _, q := range got {
		out[q.Quarter] = q
	}
	return out
}

// Mid-December: Q4 is open with reassessments (AVAILABLE) and Q3's grace period
// ended in mid-October with nothing completed (MISSED).
func TestReviewStatus_AvailableAndMissed(t *testing.T) {
	repo := &stubReviewRepo{rows: map[string]int{"2026-10-01": 14}}
	got := statusOf(t, repo, dec8)

	if q4 := got["Q4"]; q4.State != model.ReviewStateAvailable || q4.ReassessedCount != 14 || q4.CompleteBy != "2027-01-14" {
		t.Fatalf("Q4 = %+v", q4)
	}
	if q3 := got["Q3"]; q3.State != model.ReviewStateMissed {
		t.Fatalf("Q3 = %+v, want MISSED", q3)
	}
	// The report is read only where the window is open and nothing is completed:
	// Q3 is closed, so its rows are never fetched.
	if len(repo.listedRows) != 1 || repo.listedRows[0] != "2026-10-01" {
		t.Fatalf("rows read for %v, want only the open quarter", repo.listedRows)
	}
}

func TestReviewStatus_BlockedWhenNothingReassessed(t *testing.T) {
	got := statusOf(t, &stubReviewRepo{}, dec8)
	if got["Q4"].State != model.ReviewStateBlocked || got["Q4"].ReassessedCount != 0 {
		t.Fatalf("Q4 = %+v, want BLOCKED", got["Q4"])
	}
}

// A completed quarter is COMPLETED — carrying who did it — whether its window is
// open or long closed, and its report is not re-read.
func TestReviewStatus_Completed(t *testing.T) {
	repo := &stubReviewRepo{completions: map[string]model.ReviewCompletion{
		"2026-Q4": {ID: 1, CreatedBy: "u1", CreatedAt: dec8},
		"2026-Q3": {ID: 2, CreatedBy: "u2", CreatedAt: time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)},
	}}
	got := statusOf(t, repo, dec8)
	for _, q := range []string{"Q3", "Q4"} {
		if got[q].State != model.ReviewStateCompleted || got[q].Completion == nil {
			t.Fatalf("%s = %+v, want COMPLETED with its completion", q, got[q])
		}
	}
	if got["Q4"].Completion.CreatedBy != "u1" {
		t.Fatalf("Q4 completed by %q", got["Q4"].Completion.CreatedBy)
	}
	if len(repo.listedRows) != 0 {
		t.Fatalf("report rows read for a completed quarter: %v", repo.listedRows)
	}
}

// Early January: Q4's grace period is open (it can still be completed) while Q1
// has just begun with nothing reassessed yet.
func TestReviewStatus_OverlapAcrossTheYearBoundary(t *testing.T) {
	repo := &stubReviewRepo{rows: map[string]int{"2026-10-01": 5}}
	got := statusOf(t, repo, time.Date(2027, time.January, 5, 9, 0, 0, 0, time.UTC))

	if got["Q4"].State != model.ReviewStateAvailable || got["Q4"].Year != 2026 {
		t.Fatalf("Q4 2026 = %+v, want AVAILABLE", got["Q4"])
	}
	if got["Q1"].State != model.ReviewStateBlocked || got["Q1"].Year != 2027 {
		t.Fatalf("Q1 2027 = %+v, want BLOCKED", got["Q1"])
	}
}

func TestReviewStatus_RejectsBadRegister(t *testing.T) {
	_, err := NewReviewService(&stubReviewRepo{}).Status(context.Background(), 0, dec8)
	var ae *apierror.Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusBadRequest {
		t.Fatalf("err = %v, want a 400", err)
	}
}

// The window is enforced in the service, not just in the UI: a hand-made request
// for a quarter that has not started, or whose grace period passed, never
// reaches the repository.
func TestReviewClaim_EnforcesTheWindow(t *testing.T) {
	cases := []struct {
		name string
		q    model.ReviewQuarter
		now  time.Time
		ok   bool
	}{
		{"current quarter", model.ReviewQuarter{Year: 2026, Number: 4}, dec8, true},
		{"previous quarter inside its grace period", model.ReviewQuarter{Year: 2026, Number: 4}, time.Date(2027, 1, 14, 23, 0, 0, 0, time.UTC), true},
		{"previous quarter after its grace period", model.ReviewQuarter{Year: 2026, Number: 4}, time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), false},
		{"a quarter not yet started", model.ReviewQuarter{Year: 2027, Number: 1}, dec8, false},
		{"a quarter long past", model.ReviewQuarter{Year: 2025, Number: 4}, dec8, false},
	}
	for _, c := range cases {
		repo := &stubReviewRepo{}
		claimed, _, _, err := NewReviewService(repo).Claim(context.Background(), 3, c.q, "u", c.now)
		if c.ok {
			if err != nil || !claimed || repo.claims != 1 || repo.gotYear != c.q.Year || repo.gotQuarter != c.q.Label() {
				t.Errorf("%s: claimed=%v err=%v claims=%d (%d %s)", c.name, claimed, err, repo.claims, repo.gotYear, repo.gotQuarter)
			}
			continue
		}
		var ae *apierror.Error
		if !errors.As(err, &ae) || ae.StatusCode != http.StatusUnprocessableEntity || repo.claims != 0 {
			t.Errorf("%s: err=%v claims=%d, want a 422 and no repository call", c.name, err, repo.claims)
		}
	}
}

func TestReviewClaim_RejectsMissingInputs(t *testing.T) {
	repo := &stubReviewRepo{}
	svc := NewReviewService(repo)
	q := model.ReviewQuarter{Year: 2026, Number: 4}
	if _, _, _, err := svc.Claim(context.Background(), 0, q, "u", dec8); err == nil {
		t.Error("register 0 accepted")
	}
	if _, _, _, err := svc.Claim(context.Background(), 3, q, "", dec8); err == nil {
		t.Error("empty user accepted")
	}
	if repo.claims != 0 {
		t.Error("a rejected claim reached the repository")
	}
}

func TestReviewCompletion(t *testing.T) {
	q := model.ReviewQuarter{Year: 2026, Number: 4}
	repo := &stubReviewRepo{completions: map[string]model.ReviewCompletion{"2026-Q4": {ID: 5, CreatedBy: "u"}}}
	svc := NewReviewService(repo)

	if c, err := svc.Completion(context.Background(), 3, q); err != nil || c == nil || c.ID != 5 {
		t.Fatalf("got %+v %v, want the recorded completion", c, err)
	}
	if c, err := svc.Completion(context.Background(), 3, model.ReviewQuarter{Year: 2026, Number: 3}); err != nil || c != nil {
		t.Fatalf("got %+v %v, want nil for a quarter with none", c, err)
	}
	if _, err := svc.Completion(context.Background(), 0, q); err == nil {
		t.Fatal("register 0 accepted")
	}
}
