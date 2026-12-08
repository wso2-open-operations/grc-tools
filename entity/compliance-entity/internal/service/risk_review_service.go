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
	"time"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/repository"
)

type riskReviewService struct {
	repo repository.RiskReviewRepository
}

// NewRiskReviewService constructs a RiskReviewService.
func NewRiskReviewService(repo repository.RiskReviewRepository) RiskReviewService {
	return &riskReviewService{repo: repo}
}

// Bounds on risk_year: wide enough for any real data, narrow enough that a
// stray value (a timestamp, a zero) is rejected rather than stored.
const (
	minReviewYear = 2000
	maxReviewYear = 2200
)

func validReviewYear(y int) bool { return y >= minReviewYear && y <= maxReviewYear }

func (s *riskReviewService) ClaimRiskReviewCompletion(ctx context.Context, req domain.ClaimRiskReviewCompletionRequest) (domain.ClaimRiskReviewCompletionResponse, error) {
	if req.SourceRegisterID <= 0 {
		return domain.ClaimRiskReviewCompletionResponse{}, &apierror.ValidationError{Msg: "sourceRegisterId must be a positive integer"}
	}
	if !validReviewYear(req.RiskYear) {
		return domain.ClaimRiskReviewCompletionResponse{}, &apierror.ValidationError{Msg: "riskYear is out of range"}
	}
	if !validRiskQuarters[req.RiskQuarter] {
		return domain.ClaimRiskReviewCompletionResponse{}, &apierror.ValidationError{Msg: "riskQuarter must be Q1, Q2, Q3 or Q4"}
	}
	if req.CreatedBy == "" {
		return domain.ClaimRiskReviewCompletionResponse{}, &apierror.ValidationError{Msg: "createdBy is required"}
	}
	id, claimed, existing, err := s.repo.ClaimRiskReviewCompletion(ctx, req)
	if err != nil {
		return domain.ClaimRiskReviewCompletionResponse{}, err
	}
	if !claimed {
		return domain.ClaimRiskReviewCompletionResponse{Claimed: false, Completion: existing}, nil
	}
	return domain.ClaimRiskReviewCompletionResponse{Claimed: true, ID: id}, nil
}

func (s *riskReviewService) ReleaseRiskReviewCompletion(ctx context.Context, id int64) error {
	if id <= 0 {
		return &apierror.ValidationError{Msg: "id must be a positive integer"}
	}
	return s.repo.ReleaseRiskReviewCompletion(ctx, id)
}

func (s *riskReviewService) ListRiskReviewCompletions(ctx context.Context, registerID, year int, quarter string) (domain.ListRiskReviewCompletionsResponse, error) {
	if registerID <= 0 {
		return domain.ListRiskReviewCompletionsResponse{}, &apierror.ValidationError{Msg: "registerId must be a positive integer"}
	}
	if year != 0 && !validReviewYear(year) {
		return domain.ListRiskReviewCompletionsResponse{}, &apierror.ValidationError{Msg: "year is out of range"}
	}
	if quarter != "" && !validRiskQuarters[quarter] {
		return domain.ListRiskReviewCompletionsResponse{}, &apierror.ValidationError{Msg: "quarter must be Q1, Q2, Q3 or Q4"}
	}
	list, err := s.repo.ListRiskReviewCompletions(ctx, registerID, year, quarter)
	if err != nil {
		return domain.ListRiskReviewCompletionsResponse{}, err
	}
	return domain.ListRiskReviewCompletionsResponse{Completions: list}, nil
}

func (s *riskReviewService) ListQuarterlyReassessments(ctx context.Context, registerID int, from, to string) (domain.ListQuarterlyReassessmentsResponse, error) {
	if registerID <= 0 {
		return domain.ListQuarterlyReassessmentsResponse{}, &apierror.ValidationError{Msg: "registerId must be a positive integer"}
	}
	if !isoDate.MatchString(from) || !isoDate.MatchString(to) {
		return domain.ListQuarterlyReassessmentsResponse{}, &apierror.ValidationError{Msg: "from and to must be dates in YYYY-MM-DD format"}
	}
	f, errF := time.Parse("2006-01-02", from)
	t, errT := time.Parse("2006-01-02", to)
	if errF != nil || errT != nil {
		return domain.ListQuarterlyReassessmentsResponse{}, &apierror.ValidationError{Msg: "from and to must be valid dates"}
	}
	if !f.Before(t) {
		return domain.ListQuarterlyReassessmentsResponse{}, &apierror.ValidationError{Msg: "from must be before to"}
	}
	list, err := s.repo.ListQuarterlyReassessments(ctx, registerID, from, to)
	if err != nil {
		return domain.ListQuarterlyReassessmentsResponse{}, err
	}
	return domain.ListQuarterlyReassessmentsResponse{Reassessments: list}, nil
}
