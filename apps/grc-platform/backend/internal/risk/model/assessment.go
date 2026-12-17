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

package model

import "time"

// SameCalendarDate reports whether a and b name the same YYYY-MM-DD day. The
// risk's stored date reads back as RFC3339 ("2026-11-30T00:00:00Z") while a
// form sends it back as "2026-11-30", so comparing the raw strings would treat
// an untouched date as a change.
func SameCalendarDate(a, b string) bool {
	day := func(s string) string {
		if len(s) > len("2006-01-02") {
			return s[:len("2006-01-02")]
		}
		return s
	}
	return day(a) == day(b)
}

// RiskAssessment represents one residual risk reassessment entry,
// mapping to the `risk_assessment` table.
type RiskAssessment struct {
	ID               int       `json:"id"`
	RiskID           int       `json:"risk_id"`
	ScoreID          int       `json:"score_id"`
	Progress         string    `json:"progress"`
	ReassessmentDate string    `json:"reassessment_date"`
	AssessedBy       string    `json:"assessed_by"`
	CreatedAt        time.Time `json:"created_at"`
	// Resolved from risk_score join — populated by GetByID/List queries.
	ResidualLikelihood int    `json:"residual_likelihood"`
	ResidualImpact     int    `json:"residual_impact"`
	ResidualRating     int    `json:"residual_rating"`
	ResidualLevel      string `json:"residual_level"`
	ResidualColorCode  string `json:"residual_color_code"`
	// IsInitial marks a synthetic entry representing the risk's gross score,
	// prepended by GetByID so the assessment log always shows the full lineage
	// (gross → reassessment → reassessment ...) even though it isn't a real
	// risk_assessment row.
	IsInitial bool `json:"is_initial,omitempty"`
}

// CreateAssessmentRequest is the payload for POST /api/v1/risks/{id}/assess.
type CreateAssessmentRequest struct {
	Likelihood       int    `json:"likelihood"`
	Impact           int    `json:"impact"`
	Progress         string `json:"progress"`
	ReassessmentDate string `json:"reassessment_date"`

	// Optional corrections to the risk made while reassessing it. Assigner
	// only (the handler enforces it), saved in the same transaction as the
	// assessment, and never sent back through approval. A nil field leaves the
	// risk as it is.
	OwnerID              *int    `json:"owner_id,omitempty"`
	ManagementApproverID *int    `json:"management_approver_id,omitempty"`
	ImplementationDate   *string `json:"implementation_date,omitempty"` // YYYY-MM-DD
	// AssignerID hands the risk to another Risk Assigner. ActionOwnerID is the
	// owner of the risk's own action plan, so it needs a plan to exist.
	AssignerID    *int `json:"assigner_id,omitempty"`
	ActionOwnerID *int `json:"action_owner_id,omitempty"`
	// TreatmentStrategy changes how the risk is treated (REMEDIATE, ACCEPT,
	// TRANSFER or AVOID). Assigner only, like the fields above.
	TreatmentStrategy *string `json:"treatment_strategy,omitempty"`

	// Current is the risk as loaded by the handler, so the repository can write
	// a change-log entry per field that actually changed. Never read from JSON.
	Current *RiskDetail `json:"-"`

	// AILikelihoodSuggestion is the Residual counterpart to
	// CreateRiskRequest.AILikelihoodSuggestion — set only when the user
	// clicked "Suggest Likelihood" during this reassessment. Every
	// reassessment is a fresh opportunity to suggest (unlike Gross, which is
	// creation-only), since Likelihood is re-checked live each time.
	AILikelihoodSuggestion *AILikelihoodSuggestion `json:"ai_likelihood_suggestion,omitempty"`
}
