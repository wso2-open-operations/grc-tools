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

package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/service"
)

// RiskReviewHandler handles the quarterly risk review routes.
type RiskReviewHandler struct{ svc service.RiskReviewService }

// NewRiskReviewHandler constructs a RiskReviewHandler.
func NewRiskReviewHandler(svc service.RiskReviewService) *RiskReviewHandler {
	return &RiskReviewHandler{svc: svc}
}

// ClaimRiskReviewCompletion handles POST /risk/review-completions/claim. An
// already-completed quarter is a normal 200 with claimed=false, not an error.
func (h *RiskReviewHandler) ClaimRiskReviewCompletion(w http.ResponseWriter, r *http.Request) {
	var req domain.ClaimRiskReviewCompletionRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.ClaimRiskReviewCompletion(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// ReleaseRiskReviewCompletion handles DELETE /risk/review-completions/{id}/claim
// — releases a claim whose email failed, so the quarter can be completed again.
func (h *RiskReviewHandler) ReleaseRiskReviewCompletion(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeServiceError(w, r, &apierror.ValidationError{Msg: "id must be a positive integer"})
		return
	}
	if err := h.svc.ReleaseRiskReviewCompletion(r.Context(), id); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListRiskReviewCompletions handles GET /risk/review-completions?registerId=
// [&year=][&quarter=].
func (h *RiskReviewHandler) ListRiskReviewCompletions(w http.ResponseWriter, r *http.Request) {
	registerID, err := strconv.Atoi(r.URL.Query().Get("registerId"))
	if err != nil {
		writeServiceError(w, r, &apierror.ValidationError{Msg: "registerId must be a positive integer"})
		return
	}
	year := 0
	if v := r.URL.Query().Get("year"); v != "" {
		if year, err = strconv.Atoi(v); err != nil {
			writeServiceError(w, r, &apierror.ValidationError{Msg: "year must be an integer"})
			return
		}
	}
	resp, err := h.svc.ListRiskReviewCompletions(r.Context(), registerID, year, r.URL.Query().Get("quarter"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// ListQuarterlyReassessments handles GET /risk/quarterly-reassessments?
// registerId=&from=&to= (YYYY-MM-DD, from inclusive, to exclusive).
func (h *RiskReviewHandler) ListQuarterlyReassessments(w http.ResponseWriter, r *http.Request) {
	registerID, err := strconv.Atoi(r.URL.Query().Get("registerId"))
	if err != nil {
		writeServiceError(w, r, &apierror.ValidationError{Msg: "registerId must be a positive integer"})
		return
	}
	resp, err := h.svc.ListQuarterlyReassessments(r.Context(), registerID, r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
