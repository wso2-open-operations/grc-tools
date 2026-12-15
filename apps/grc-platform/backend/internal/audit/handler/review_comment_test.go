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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// fakeControlSvc returns a control in whatever status the test sets and
// records status writes. UpdateStatus fails on purpose so a request that
// passes the comment check stops there (500) without reaching the
// notification path.
type fakeControlSvc struct {
	service.ControlService
	status  string
	updates int
}

func (f *fakeControlSvc) GetByID(_ context.Context, _, controlID int) (*model.AuditControl, error) {
	return &model.AuditControl{ID: controlID, AuditorID: intPtr(visAuditorUserID), Status: f.status}, nil
}

func (f *fakeControlSvc) UpdateStatus(context.Context, int, int, model.UpdateStatusRequest, string) error {
	f.updates++
	return errors.New("stop here")
}

type fakeEvidenceSvc struct {
	service.EvidenceService
	roundWrites int
}

func (f *fakeEvidenceSvc) LatestRound(context.Context, int, int) (*model.AuditEvidence, error) {
	return &model.AuditEvidence{ID: 11}, nil
}

func (f *fakeEvidenceSvc) UpdateRoundStatus(context.Context, int, string, string) error {
	f.roundWrites++
	return nil
}

type fakePopulationSvc struct {
	service.PopulationService
	roundWrites int
}

func (f *fakePopulationSvc) LatestRound(context.Context, int, int) (*model.AuditPopulation, error) {
	return &model.AuditPopulation{ID: 12}, nil
}

func (f *fakePopulationSvc) UpdateRoundStatus(context.Context, int, string, string) error {
	f.roundWrites++
	return nil
}

// Every rejection — evidence or population, internal review or auditor
// validation — must carry a non-blank comment.
func TestDecideRound_RejectRequiresComment(t *testing.T) {
	endpoints := []struct {
		name   string
		status string
		priv   map[string]bool
		call   func(h *evidenceHandler, w http.ResponseWriter, r *http.Request)
	}{
		{"evidence review", "EVIDENCE_INTERNAL_REVIEW", map[string]bool{privilege.ReviewEvidence: true}, (*evidenceHandler).reviewEvidence},
		{"evidence validate", "EVIDENCE_UNDER_VALIDATION", externalAuditor, (*evidenceHandler).validateEvidence},
		{"population review", "POPULATION_INTERNAL_REVIEW", map[string]bool{privilege.ReviewEvidence: true}, (*evidenceHandler).reviewPopulation},
		{"population validate", "POPULATION_UNDER_VALIDATION", externalAuditor, (*evidenceHandler).validatePopulation},
	}
	bodies := []struct {
		name       string
		body       string
		wantStatus int
		wantWrites bool
	}{
		{"no comment", `{"decision":"REJECT"}`, http.StatusBadRequest, false},
		{"null comment", `{"decision":"REJECT","comment":null}`, http.StatusBadRequest, false},
		{"empty comment", `{"decision":"REJECT","comment":""}`, http.StatusBadRequest, false},
		{"blank comment", `{"decision":"REJECT","comment":"  \n\t"}`, http.StatusBadRequest, false},
		{"with comment proceeds", `{"decision":"REJECT","comment":"Missing Q3 logs"}`, http.StatusInternalServerError, true},
	}
	for _, ep := range endpoints {
		for _, tc := range bodies {
			t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
				ctrl, ev, pop := &fakeControlSvc{status: ep.status}, &fakeEvidenceSvc{}, &fakePopulationSvc{}
				h := &evidenceHandler{svc: ev, popSvc: pop, controlSvc: ctrl}
				req := requestAs(t, visAuditorUserID, ep.priv, "/x", nil)
				req.Body = httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(tc.body)).Body
				rec := httptest.NewRecorder()
				ep.call(h, rec, req)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body)
				}
				wrote := ev.roundWrites+pop.roundWrites+ctrl.updates > 0
				if wrote != tc.wantWrites {
					t.Errorf("state written = %v, want %v", wrote, tc.wantWrites)
				}
			})
		}
	}
}
