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

package handler

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	riskservice "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// fakeEscalationSvc answers only ResolveOpen, the one call handleCompleteRisk
// makes. The embedded interface is nil, so any other call panics loudly.
type fakeEscalationSvc struct{ riskservice.EscalationService }

func (fakeEscalationSvc) ResolveOpen(context.Context, int, string) error { return nil }

// assignerGrantsIn is the Risk Assigner role's relevant grants in one register.
func assignerGrantsIn(team int) map[int]map[string]bool {
	return map[int]map[string]bool{team: {
		privilege.ViewRisks: true, privilege.CompleteRisk: true, privilege.ManageActionPlans: true,
	}}
}

// TestHandleCompleteRisk_RegisterWide: submitting a risk for completion is gated
// by RISK_COMPLETE in the risk's source register, and not by being the risk's
// named assigner.
func TestHandleCompleteRisk_RegisterWide(t *testing.T) {
	const namedAssignerID = 7

	cases := []struct {
		name       string
		callerID   int
		byTeam     map[int]map[string]bool
		wantStatus int
		wantCalled bool
	}{
		{"named assigner", namedAssignerID, assignerGrantsIn(asgardeo), http.StatusNoContent, true},
		{"another assigner in the same register", 99, assignerGrantsIn(asgardeo), http.StatusNoContent, true},
		{"assigner in a different register", 99, assignerGrantsIn(choreo), http.StatusForbidden, false},
		{"named assigner without RISK_COMPLETE", namedAssignerID, ownerIn(asgardeo), http.StatusForbidden, false},
		{"no grants", 99, nil, http.StatusForbidden, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			risk := &fakeRiskSvc{byID: map[int]*model.RiskDetail{
				1: {ID: 1, SourceRegisterID: asgardeo, AssignmentTeamID: choreo, AssignerID: namedAssignerID, OwnerID: 11},
			}}
			d := &Deps{
				Risk:       risk,
				Escalation: fakeEscalationSvc{},
				Users:      fakeUserRepo{uuid: "test-caller-uuid", id: c.callerID},
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/risks/1/complete", nil).
				WithContext(contextForGrants(t, nil, c.byTeam))
			req.SetPathValue("id", "1")
			rec := httptest.NewRecorder()

			d.handleCompleteRisk(rec, req)

			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, c.wantStatus, rec.Body.String())
			}
			if called := risk.completeCalls > 0; called != c.wantCalled {
				t.Fatalf("service called = %v, want %v", called, c.wantCalled)
			}
		})
	}
}

// TestCanCompleteActionItemsIsScoped: the override for completing someone
// else's action steps follows RISK_MANAGE_ACTION_PLANS (assigner) or the
// compliance override, and only in the register it was granted in.
func TestCanCompleteActionItemsIsScoped(t *testing.T) {
	assigner := contextForGrants(t, nil, assignerGrantsIn(asgardeo))
	if !canCompleteActionItemsIn(assigner, asgardeo) {
		t.Error("assigner should complete action items in their own register")
	}
	if canCompleteActionItemsIn(assigner, choreo) {
		t.Error("SECURITY: assigner completed action items in a register where they hold no grant")
	}

	if !canCompleteActionItemsIn(contextForGrants(t, nil, complianceIn(asgardeo)), asgardeo) {
		t.Error("compliance override should still complete action items")
	}
	if canCompleteActionItemsIn(contextForGrants(t, nil, ownerIn(asgardeo)), asgardeo) {
		t.Error("a risk owner must not be able to complete other people's action items")
	}
	// An Action Owner with no grants has no override; their own plans are
	// authorised by identity inside the service.
	if canCompleteActionItemsIn(contextForGrants(t, nil, nil), asgardeo) {
		t.Error("a caller with no grants must not hold the override")
	}
}

// TestActionItemHandlers_PassOverrideToService: both handlers must hand the
// service canOverride=true for an assigner of the risk's register — otherwise
// the service's action-owner check rejects them — and false for an assigner of
// another register or a caller with no grants.
func TestActionItemHandlers_PassOverrideToService(t *testing.T) {
	cases := []struct {
		name         string
		byTeam       map[int]map[string]bool
		wantOverride bool
	}{
		{"assigner in the risk's register", assignerGrantsIn(asgardeo), true},
		{"assigner in another register", assignerGrantsIn(choreo), false},
		{"plain action owner, no grants", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			newDeps := func() (*Deps, *fakeActionPlanSvc) {
				plans := &fakeActionPlanSvc{}
				return &Deps{
					Risk: &fakeRiskSvc{byID: map[int]*model.RiskDetail{
						1: {ID: 1, SourceRegisterID: asgardeo, AssignerID: 7, OwnerID: 11},
					}},
					ActionPlan: plans,
					Users:      fakeUserRepo{uuid: "test-caller-uuid", id: 99},
				}, plans
			}
			ctx := contextForGrants(t, nil, c.byTeam)

			d, plans := newDeps()
			req := httptest.NewRequest(http.MethodPatch, "/api/v1/risks/1/action-plans/5/steps/9",
				strings.NewReader(`{"status":"COMPLETED"}`)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			req.SetPathValue("id", "1")
			req.SetPathValue("planId", "5")
			req.SetPathValue("stepId", "9")
			rec := httptest.NewRecorder()
			d.handleUpdateActionPlanStep(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("step: status = %d, want 204 (body %q)", rec.Code, rec.Body.String())
			}
			if plans.stepCalls != 1 || plans.lastCanOverride != c.wantOverride {
				t.Errorf("step: calls=%d canOverride=%v, want 1 / %v", plans.stepCalls, plans.lastCanOverride, c.wantOverride)
			}

			d, plans = newDeps()
			req = httptest.NewRequest(http.MethodPost, "/api/v1/risks/1/action-plans/5/complete", nil).WithContext(ctx)
			req.SetPathValue("id", "1")
			req.SetPathValue("planId", "5")
			rec = httptest.NewRecorder()
			d.handleCompleteActionPlan(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("plan: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
			}
			if plans.completeCalls != 1 || plans.lastCanOverride != c.wantOverride {
				t.Errorf("plan: calls=%d canOverride=%v, want 1 / %v", plans.completeCalls, plans.lastCanOverride, c.wantOverride)
			}
		})
	}
}

// fakeEvidenceSvc answers only Upload — the single call the handler makes once
// its gate has passed. The embedded interface is nil, so anything else panics.
type fakeEvidenceSvc struct {
	riskservice.EvidenceService
	uploads *int
}

func (f fakeEvidenceSvc) Upload(_ context.Context, riskID int, evidenceType string, planID *int, fileName, _ string, _ io.Reader, _ string, _ string) (*model.RiskEvidence, error) {
	*f.uploads++
	return &model.RiskEvidence{ID: 1, RiskID: riskID, FileName: fileName, EvidenceType: evidenceType, ActionPlanID: planID}, nil
}

// TestHandleUploadCompletionEvidence_AssignerMayAttach: an assigner who may
// complete a plan must also be able to attach its completion evidence, which
// "Complete Action Plan" requires. Otherwise they could mark every step done and
// then be stopped at the last one.
func TestHandleUploadCompletionEvidence_AssignerMayAttach(t *testing.T) {
	cases := []struct {
		name       string
		byTeam     map[int]map[string]bool
		callerID   int
		wantStatus int
	}{
		{"assigner in the risk's register, not the action owner", assignerGrantsIn(asgardeo), 99, http.StatusCreated},
		{"the plan's action owner with no grants", nil, 20, http.StatusCreated},
		{"assigner in another register", assignerGrantsIn(choreo), 99, http.StatusForbidden},
		{"someone else with no grants", nil, 99, http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			uploads := 0
			owner := 20
			d := &Deps{
				Risk: &fakeRiskSvc{byID: map[int]*model.RiskDetail{
					1: {ID: 1, SourceRegisterID: asgardeo, AssignerID: 7, OwnerID: 11},
				}},
				ActionPlan: &fakeActionPlanSvc{plans: []*model.ActionPlan{{ID: 5, RiskID: 1, ActionOwnerID: &owner}}},
				Evidence:   fakeEvidenceSvc{uploads: &uploads},
				Users:      fakeUserRepo{uuid: "test-caller-uuid", id: c.callerID},
			}

			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			_ = mw.WriteField("evidenceType", "FINAL_APPROVAL_ATTACHMENT")
			_ = mw.WriteField("actionPlanId", "5")
			fw, _ := mw.CreateFormFile("file", "proof.txt")
			_, _ = fw.Write([]byte("evidence"))
			_ = mw.Close()

			req := httptest.NewRequest(http.MethodPost, "/api/v1/risks/1/evidence", &body).
				WithContext(contextForGrants(t, nil, c.byTeam))
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.SetPathValue("id", "1")
			rec := httptest.NewRecorder()

			d.handleUploadRiskEvidence(rec, req)

			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, c.wantStatus, rec.Body.String())
			}
			if reached := uploads > 0; reached != (c.wantStatus == http.StatusCreated) {
				t.Fatalf("upload reached service = %v, want %v", reached, c.wantStatus == http.StatusCreated)
			}
		})
	}
}
