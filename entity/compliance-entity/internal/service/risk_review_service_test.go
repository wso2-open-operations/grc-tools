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
)

// stubRiskReviewRepo records whether the repository was reached — what the
// validation tests assert, since a malformed request reaching MySQL is what the
// validation exists to stop.
type stubRiskReviewRepo struct{ called bool }

func (s *stubRiskReviewRepo) ClaimRiskReviewCompletion(context.Context, domain.ClaimRiskReviewCompletionRequest) (int64, bool, *domain.RiskReviewCompletion, error) {
	s.called = true
	return 1, true, nil, nil
}
func (s *stubRiskReviewRepo) ReleaseRiskReviewCompletion(context.Context, int64) error {
	s.called = true
	return nil
}
func (s *stubRiskReviewRepo) ListRiskReviewCompletions(context.Context, int, int, string) ([]domain.RiskReviewCompletion, error) {
	s.called = true
	return nil, nil
}
func (s *stubRiskReviewRepo) ListQuarterlyReassessments(context.Context, int, string, string) ([]domain.QuarterlyReassessment, error) {
	s.called = true
	return nil, nil
}

func isValidation(err error) bool {
	var ve *apierror.ValidationError
	return errors.As(err, &ve)
}

func TestClaimRiskReviewCompletion_RejectsBadRequests(t *testing.T) {
	valid := domain.ClaimRiskReviewCompletionRequest{SourceRegisterID: 3, RiskYear: 2026, RiskQuarter: "Q4", CreatedBy: "u"}
	cases := map[string]func(*domain.ClaimRiskReviewCompletionRequest){
		"zero register":     func(r *domain.ClaimRiskReviewCompletionRequest) { r.SourceRegisterID = 0 },
		"year 0":            func(r *domain.ClaimRiskReviewCompletionRequest) { r.RiskYear = 0 },
		"year is a unix ts": func(r *domain.ClaimRiskReviewCompletionRequest) { r.RiskYear = 1796688000 },
		"Q5":                func(r *domain.ClaimRiskReviewCompletionRequest) { r.RiskQuarter = "Q5" },
		"lowercase q4":      func(r *domain.ClaimRiskReviewCompletionRequest) { r.RiskQuarter = "q4" },
		"empty quarter":     func(r *domain.ClaimRiskReviewCompletionRequest) { r.RiskQuarter = "" },
		"no createdBy":      func(r *domain.ClaimRiskReviewCompletionRequest) { r.CreatedBy = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &stubRiskReviewRepo{}
			req := valid
			mutate(&req)
			_, err := NewRiskReviewService(repo).ClaimRiskReviewCompletion(context.Background(), req)
			if !isValidation(err) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if repo.called {
				t.Fatal("repository reached with a malformed request")
			}
		})
	}
}

func TestClaimRiskReviewCompletion_Valid(t *testing.T) {
	repo := &stubRiskReviewRepo{}
	resp, err := NewRiskReviewService(repo).ClaimRiskReviewCompletion(context.Background(),
		domain.ClaimRiskReviewCompletionRequest{SourceRegisterID: 3, RiskYear: 2026, RiskQuarter: "Q4", CreatedBy: "u"})
	if err != nil || !resp.Claimed || resp.ID != 1 || !repo.called {
		t.Fatalf("resp=%+v err=%v called=%v", resp, err, repo.called)
	}
}

func TestListQuarterlyReassessments_RejectsBadWindows(t *testing.T) {
	cases := map[string]struct {
		reg      int
		from, to string
	}{
		"zero register":   {0, "2026-10-01", "2027-01-01"},
		"bad from":        {3, "01/10/2026", "2027-01-01"},
		"datetime":        {3, "2026-10-01T00:00:00Z", "2027-01-01"},
		"impossible date": {3, "2026-13-45", "2027-01-01"},
		"from after to":   {3, "2027-01-01", "2026-10-01"},
		"empty window":    {3, "2026-10-01", "2026-10-01"},
		"missing to":      {3, "2026-10-01", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &stubRiskReviewRepo{}
			_, err := NewRiskReviewService(repo).ListQuarterlyReassessments(context.Background(), c.reg, c.from, c.to)
			if !isValidation(err) || repo.called {
				t.Fatalf("err=%v called=%v, want ValidationError and no repo call", err, repo.called)
			}
		})
	}
}

func TestListRiskReviewCompletions_RejectsBadFilters(t *testing.T) {
	svc := NewRiskReviewService(&stubRiskReviewRepo{})
	for name, run := range map[string]func() error{
		"zero register": func() error { _, e := svc.ListRiskReviewCompletions(context.Background(), 0, 0, ""); return e },
		"bad year":      func() error { _, e := svc.ListRiskReviewCompletions(context.Background(), 3, 5, ""); return e },
		"bad quarter":   func() error { _, e := svc.ListRiskReviewCompletions(context.Background(), 3, 0, "Q9"); return e },
	} {
		if !isValidation(run()) {
			t.Errorf("%s: want ValidationError", name)
		}
	}
}

func TestReleaseRiskReviewCompletion_RejectsBadID(t *testing.T) {
	repo := &stubRiskReviewRepo{}
	if err := NewRiskReviewService(repo).ReleaseRiskReviewCompletion(context.Background(), 0); !isValidation(err) || repo.called {
		t.Fatalf("err=%v called=%v", err, repo.called)
	}
}
