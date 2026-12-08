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

package domain

import "time"

// =============================================================================
// Risk review completion (risk_review_completion)
// =============================================================================

// RiskReviewCompletion records that a register's risk review for one quarter
// was completed — the "Completed the Risk Review for Qx" button.
//
// RiskYear and RiskQuarter name the quarter REVIEWED. They are not the quarter
// CreatedOn falls in: a review can be completed up to 14 days after its
// quarter ends.
type RiskReviewCompletion struct {
	ID               int64     `json:"id"`
	SourceRegisterID int       `json:"sourceRegisterId"`
	RiskYear         int       `json:"riskYear"`
	RiskQuarter      string    `json:"riskQuarter"` // Q1 | Q2 | Q3 | Q4
	CreatedBy        string    `json:"createdBy"`   // UUID of the Risk Assigner who completed it
	CreatedOn        time.Time `json:"createdOn"`
}

// ClaimRiskReviewCompletionRequest is the payload for POST
// /risk/review-completions/claim. The insert it triggers either succeeds (the
// caller now owns sending that review's email) or collides on
// uq_risk_review_completion (the quarter was already completed). It is the only
// way a row gets into risk_review_completion.
type ClaimRiskReviewCompletionRequest struct {
	SourceRegisterID int    `json:"sourceRegisterId"`
	RiskYear         int    `json:"riskYear"`
	RiskQuarter      string `json:"riskQuarter"`
	// CreatedBy is the clicking user's UUID.
	CreatedBy string `json:"createdBy"`
}

// ClaimRiskReviewCompletionResponse is returned by POST
// /risk/review-completions/claim. Claimed is false when the quarter was already
// completed — an expected outcome, not an error — and Completion then holds the
// existing row so the caller can say who completed it. On a win only ID is set:
// the insert has already committed, so no read-back is made that could fail and
// strand the claim.
type ClaimRiskReviewCompletionResponse struct {
	Claimed    bool                  `json:"claimed"`
	ID         int64                 `json:"id,omitempty"`
	Completion *RiskReviewCompletion `json:"completion,omitempty"`
}

// ListRiskReviewCompletionsResponse is returned by GET /risk/review-completions.
type ListRiskReviewCompletionsResponse struct {
	Completions []RiskReviewCompletion `json:"completions"`
}

// QuarterlyReassessment is one risk reassessed inside a date window: its latest
// assessment in that window, with the residual rating before and after.
//
// Owner, assigner and approver are user ids and UUIDs only — the user table
// stores nothing else, so names and emails are resolved by the caller.
type QuarterlyReassessment struct {
	RiskID            int    `json:"riskId"`
	RiskCode          string `json:"riskCode"`
	RiskTitle         string `json:"riskTitle"`
	RiskDescription   string `json:"riskDescription"`
	ImpactDescription string `json:"impactDescription"`

	OwnerID                int     `json:"ownerId"`
	OwnerUUID              string  `json:"ownerUuid"`
	AssignerID             int     `json:"assignerId"`
	AssignerUUID           string  `json:"assignerUuid"`
	ManagementApproverID   *int    `json:"managementApproverId"`
	ManagementApproverUUID *string `json:"managementApproverUuid"`

	// AssessedOn is when the assessment was saved — the date that places a risk
	// in a quarter. NextReassessmentDate is the date the assessor entered in the
	// Reassess dialog (YYYY-MM-DD), which is the NEXT due date, not when the
	// assessment happened.
	AssessedOn           time.Time `json:"assessedOn"`
	NextReassessmentDate string    `json:"nextReassessmentDate"`
	Progress             string    `json:"progress"`
	AssessedBy           string    `json:"assessedBy"`

	// Previous* is the residual rating in force before the window opened (the
	// last earlier assessment, else the gross score); null if neither exists.
	PreviousRating *int    `json:"previousRating"`
	PreviousLevel  *string `json:"previousLevel"`
	NewRating      int     `json:"newRating"`
	NewLevel       string  `json:"newLevel"`
}

// ListQuarterlyReassessmentsResponse is returned by GET
// /risk/quarterly-reassessments.
type ListQuarterlyReassessmentsResponse struct {
	Reassessments []QuarterlyReassessment `json:"reassessments"`
}
