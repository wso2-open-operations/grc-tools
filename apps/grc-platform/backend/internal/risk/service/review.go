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
	"net/http"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/repository"
)

// ReviewService is the quarterly risk review's business logic: which quarters
// a register can complete now, what each one's state is, and the claim.
type ReviewService interface {
	// Status returns the register's review state for the current quarter and the
	// previous one (see model.RegisterReviewStatus). A previous quarter is
	// included only while it is completable, or completed, or was missed — a
	// quarter further back is history, not something to show.
	Status(ctx context.Context, registerID int, now time.Time) ([]model.ReviewQuarterStatus, error)
	// Reassessed returns the risks reassessed in the quarter.
	Reassessed(ctx context.Context, registerID int, q model.ReviewQuarter) ([]model.QuarterlyReassessment, error)
	// Claim records the completion; claimed=false means it was already done.
	Claim(ctx context.Context, registerID int, q model.ReviewQuarter, by string, now time.Time) (claimed bool, id int64, existing *model.ReviewCompletion, err error)
	// Release gives a claim back after a failed send.
	Release(ctx context.Context, id int64) error
	// Completion returns the register's recorded completion for the quarter, or
	// nil if there is none.
	Completion(ctx context.Context, registerID int, q model.ReviewQuarter) (*model.ReviewCompletion, error)
}

type reviewService struct {
	repo repository.ReviewRepository
}

// NewReviewService creates a ReviewService backed by the given repository.
func NewReviewService(repo repository.ReviewRepository) ReviewService {
	return &reviewService{repo: repo}
}

// window is the [from, to) date pair a quarter's reassessments are read over.
func window(q model.ReviewQuarter) (from, to string) {
	return q.Start().Format("2006-01-02"), q.EndExclusive().Format("2006-01-02")
}

func (s *reviewService) Reassessed(ctx context.Context, registerID int, q model.ReviewQuarter) ([]model.QuarterlyReassessment, error) {
	if registerID <= 0 {
		return nil, badRequest("registerId must be a positive integer")
	}
	from, to := window(q)
	return s.repo.ListReassessed(ctx, registerID, from, to)
}

func (s *reviewService) Status(ctx context.Context, registerID int, now time.Time) ([]model.ReviewQuarterStatus, error) {
	if registerID <= 0 {
		return nil, badRequest("registerId must be a positive integer")
	}
	current := model.ReviewQuarterAt(now)
	quarters := []model.ReviewQuarter{current.Previous(), current}

	out := make([]model.ReviewQuarterStatus, 0, len(quarters))
	for _, q := range quarters {
		completions, err := s.repo.ListCompletions(ctx, registerID, q.Year, q.Label())
		if err != nil {
			return nil, err
		}
		var done *model.ReviewCompletion
		if len(completions) > 0 {
			done = &completions[0]
		}

		// The count only matters while the window is open and nothing is
		// completed — it is what separates AVAILABLE from BLOCKED. For any other
		// state it is not needed, so the read is skipped.
		count := 0
		if done == nil && q.WindowOpenAt(now) {
			rows, err := s.Reassessed(ctx, registerID, q)
			if err != nil {
				return nil, err
			}
			count = len(rows)
		}

		out = append(out, model.ReviewQuarterStatus{
			Year:            q.Year,
			Quarter:         q.Label(),
			State:           model.ReviewStateFor(q, now, done != nil, count),
			ReassessedCount: count,
			CompleteBy:      q.LastCompletionDate(),
			Completion:      done,
		})
	}
	return out, nil
}

func (s *reviewService) Claim(ctx context.Context, registerID int, q model.ReviewQuarter, by string, now time.Time) (bool, int64, *model.ReviewCompletion, error) {
	if registerID <= 0 {
		return false, 0, nil, badRequest("registerId must be a positive integer")
	}
	if by == "" {
		return false, 0, nil, badRequest("completing user is required")
	}
	// The window is enforced here, not just in the UI: a hand-made request for a
	// quarter that has not started, or whose grace period has passed, must not
	// record a completion.
	if !q.WindowOpenAt(now) {
		return false, 0, nil, &apierror.Error{
			StatusCode: http.StatusUnprocessableEntity,
			Body:       "the " + q.String() + " review cannot be completed now; it can be completed from the start of the quarter until " + q.LastCompletionDate(),
		}
	}
	return s.repo.Claim(ctx, registerID, q.Year, q.Label(), by)
}

func (s *reviewService) Completion(ctx context.Context, registerID int, q model.ReviewQuarter) (*model.ReviewCompletion, error) {
	if registerID <= 0 {
		return nil, badRequest("registerId must be a positive integer")
	}
	list, err := s.repo.ListCompletions(ctx, registerID, q.Year, q.Label())
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (s *reviewService) Release(ctx context.Context, id int64) error {
	if id <= 0 {
		return badRequest("id must be a positive integer")
	}
	return s.repo.Release(ctx, id)
}
