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

package entity

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/repository"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/entityclient"
)

type reviewRepository struct{ c *entityclient.Client }

// NewReviewRepository creates a Compliance Entity-backed
// repository.ReviewRepository — the quarterly risk review's completion claim
// and its reassessed-risks read.
func NewReviewRepository(c *entityclient.Client) repository.ReviewRepository {
	return &reviewRepository{c: c}
}

type entReviewCompletion struct {
	ID               int64     `json:"id"`
	SourceRegisterID int       `json:"sourceRegisterId"`
	RiskYear         int       `json:"riskYear"`
	RiskQuarter      string    `json:"riskQuarter"`
	CreatedBy        string    `json:"createdBy"`
	CreatedOn        time.Time `json:"createdOn"`
}

func (e entReviewCompletion) toModel() model.ReviewCompletion {
	return model.ReviewCompletion{
		ID: e.ID, SourceRegisterID: e.SourceRegisterID, Year: e.RiskYear,
		Quarter: e.RiskQuarter, CreatedBy: e.CreatedBy, CreatedAt: e.CreatedOn,
	}
}

type entQuarterlyReassessment struct {
	RiskID                 int       `json:"riskId"`
	RiskCode               string    `json:"riskCode"`
	RiskTitle              string    `json:"riskTitle"`
	RiskDescription        string    `json:"riskDescription"`
	ImpactDescription      string    `json:"impactDescription"`
	OwnerID                int       `json:"ownerId"`
	OwnerUUID              string    `json:"ownerUuid"`
	AssignerID             int       `json:"assignerId"`
	AssignerUUID           string    `json:"assignerUuid"`
	ManagementApproverID   *int      `json:"managementApproverId"`
	ManagementApproverUUID *string   `json:"managementApproverUuid"`
	AssessedOn             time.Time `json:"assessedOn"`
	NextReassessmentDate   string    `json:"nextReassessmentDate"`
	Progress               string    `json:"progress"`
	AssessedBy             string    `json:"assessedBy"`
	PreviousRating         *int      `json:"previousRating"`
	PreviousLevel          *string   `json:"previousLevel"`
	NewRating              int       `json:"newRating"`
	NewLevel               string    `json:"newLevel"`
}

func (e entQuarterlyReassessment) toModel() model.QuarterlyReassessment {
	return model.QuarterlyReassessment{
		RiskID: e.RiskID, RiskCode: e.RiskCode, RiskTitle: e.RiskTitle,
		RiskDescription: e.RiskDescription, ImpactDescription: e.ImpactDescription,
		OwnerID: e.OwnerID, OwnerUUID: e.OwnerUUID, AssignerID: e.AssignerID, AssignerUUID: e.AssignerUUID,
		ManagementApproverID: e.ManagementApproverID, ManagementApproverUUID: e.ManagementApproverUUID,
		AssessedOn: e.AssessedOn, NextReassessmentDate: e.NextReassessmentDate,
		Progress: e.Progress, AssessedBy: e.AssessedBy,
		PreviousRating: e.PreviousRating, PreviousLevel: e.PreviousLevel,
		NewRating: e.NewRating, NewLevel: e.NewLevel,
	}
}

func (r *reviewRepository) ListReassessed(ctx context.Context, registerID int, from, to string) ([]model.QuarterlyReassessment, error) {
	q := url.Values{}
	q.Set("registerId", strconv.Itoa(registerID))
	q.Set("from", from)
	q.Set("to", to)
	var resp struct {
		Reassessments []entQuarterlyReassessment `json:"reassessments"`
	}
	if err := r.c.Get(ctx, "/risk/quarterly-reassessments?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	out := make([]model.QuarterlyReassessment, 0, len(resp.Reassessments))
	for _, e := range resp.Reassessments {
		out = append(out, e.toModel())
	}
	return out, nil
}

func (r *reviewRepository) ListCompletions(ctx context.Context, registerID, year int, quarter string) ([]model.ReviewCompletion, error) {
	q := url.Values{}
	q.Set("registerId", strconv.Itoa(registerID))
	if year != 0 {
		q.Set("year", strconv.Itoa(year))
	}
	if quarter != "" {
		q.Set("quarter", quarter)
	}
	var resp struct {
		Completions []entReviewCompletion `json:"completions"`
	}
	if err := r.c.Get(ctx, "/risk/review-completions?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	out := make([]model.ReviewCompletion, 0, len(resp.Completions))
	for _, e := range resp.Completions {
		out = append(out, e.toModel())
	}
	return out, nil
}

// Claim asks the entity to insert the completion row. A 200 with claimed=false
// is the normal "already completed" answer, not an error — only a transport or
// server failure comes back as one, and the caller must then NOT send: it
// cannot tell whether it holds the claim.
func (r *reviewRepository) Claim(ctx context.Context, registerID, year int, quarter, by string) (bool, int64, *model.ReviewCompletion, error) {
	var resp struct {
		Claimed    bool                 `json:"claimed"`
		ID         int64                `json:"id"`
		Completion *entReviewCompletion `json:"completion"`
	}
	body := map[string]any{
		"sourceRegisterId": registerID,
		"riskYear":         year,
		"riskQuarter":      quarter,
		"createdBy":        by,
	}
	if err := r.c.Post(ctx, "/risk/review-completions/claim", body, &resp); err != nil {
		return false, 0, nil, err
	}
	if resp.Claimed {
		return true, resp.ID, nil, nil
	}
	var existing *model.ReviewCompletion
	if resp.Completion != nil {
		m := resp.Completion.toModel()
		existing = &m
	}
	return false, 0, existing, nil
}

func (r *reviewRepository) Release(ctx context.Context, id int64) error {
	return r.c.Delete(ctx, fmt.Sprintf("/risk/review-completions/%d/claim", id))
}
