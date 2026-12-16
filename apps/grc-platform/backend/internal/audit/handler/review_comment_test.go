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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/directory"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// fakeControlSvc returns a control in whatever status the test sets and
// records status writes. UpdateStatus fails on purpose so a request that
// passes the comment check stops there (500) without reaching the
// notification path.
type fakeControlSvc struct {
	service.ControlService
	status     string
	updates    int
	failUpdate bool
}

func (f *fakeControlSvc) GetByID(_ context.Context, _, controlID int) (*model.AuditControl, error) {
	return &model.AuditControl{ID: controlID, AuditorID: intPtr(visAuditorUserID), Status: f.status}, nil
}

func (f *fakeControlSvc) UpdateStatus(context.Context, int, int, model.UpdateStatusRequest, string) error {
	f.updates++
	if f.failUpdate {
		return errors.New("stop here")
	}
	return nil
}

func (f *fakeControlSvc) InScope(context.Context, int, int, model.Scope, int, []int) (bool, error) {
	return true, nil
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
		{"over-long comment", `{"decision":"REJECT","comment":"` + strings.Repeat("a", maxRejectionCommentLength+1) + `"}`, http.StatusBadRequest, false},
		{"with comment proceeds", `{"decision":"REJECT","comment":"Missing Q3 logs"}`, http.StatusInternalServerError, true},
	}
	for _, ep := range endpoints {
		for _, tc := range bodies {
			t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
				ctrl, ev, pop := &fakeControlSvc{status: ep.status, failUpdate: true}, &fakeEvidenceSvc{}, &fakePopulationSvc{}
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

// fakeCommentSvc records Add calls and serves a fixed list.
type fakeCommentSvc struct {
	service.CommentService
	added []addedComment
	list  []*model.AuditComment
}

type addedComment struct {
	content, by string
	internal    bool
}

func (f *fakeCommentSvc) Add(_ context.Context, _, _ int, req model.AddCommentRequest, internal bool, by string) (*model.AuditComment, error) {
	f.added = append(f.added, addedComment{req.Content, by, internal})
	return &model.AuditComment{}, nil
}

func (f *fakeCommentSvc) List(context.Context, int, int, bool) ([]*model.AuditComment, error) {
	return f.list, nil
}

// A rejection's reason is copied into the comment thread under the rejecter's
// own identity: internal-only for an internal reviewer, visible for an auditor.
func TestDecideRound_RejectionReasonBecomesComment(t *testing.T) {
	tests := []struct {
		name         string
		status       string
		priv         map[string]bool
		call         func(h *evidenceHandler, w http.ResponseWriter, r *http.Request)
		wantInternal bool
	}{
		{"auditor rejects evidence", "EVIDENCE_UNDER_VALIDATION", externalAuditor, (*evidenceHandler).validateEvidence, false},
		{"auditor rejects population", "POPULATION_UNDER_VALIDATION", externalAuditor, (*evidenceHandler).validatePopulation, false},
		{"internal reviewer rejects evidence", "EVIDENCE_INTERNAL_REVIEW", map[string]bool{privilege.ReviewEvidence: true}, (*evidenceHandler).reviewEvidence, true},
		{"internal reviewer rejects population", "POPULATION_INTERNAL_REVIEW", map[string]bool{privilege.ReviewEvidence: true}, (*evidenceHandler).reviewPopulation, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cm := &fakeCommentSvc{}
			h := &evidenceHandler{
				svc: &fakeEvidenceSvc{}, popSvc: &fakePopulationSvc{},
				controlSvc: &fakeControlSvc{status: tc.status}, commentSvc: cm, notify: &Deps{},
			}
			req := requestAs(t, visAuditorUserID, tc.priv, "/x", nil)
			req.Body = httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"decision":"REJECT","comment":"  Missing Q3 logs  "}`)).Body
			rec := httptest.NewRecorder()
			tc.call(h, rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body)
			}
			if len(cm.added) != 1 {
				t.Fatalf("comments added = %d, want 1", len(cm.added))
			}
			got := cm.added[0]
			if got.content != "Missing Q3 logs" || got.by != "uuid" || got.internal != tc.wantInternal {
				t.Errorf("comment = %+v, want trimmed text by %q internal=%v", got, "uuid", tc.wantInternal)
			}
		})
	}
}

// A rejection whose status change fails leaves no comment behind.
func TestDecideRound_NoCommentWhenRejectionFails(t *testing.T) {
	cm := &fakeCommentSvc{}
	ctrl := &fakeControlSvc{status: "EVIDENCE_UNDER_VALIDATION", failUpdate: true}
	h := &evidenceHandler{svc: &fakeEvidenceSvc{}, controlSvc: ctrl, commentSvc: cm, notify: &Deps{}}
	req := requestAs(t, visAuditorUserID, externalAuditor, "/x", nil)
	req.Body = httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"decision":"REJECT","comment":"nope"}`)).Body
	h.validateEvidence(httptest.NewRecorder(), req)
	if len(cm.added) != 0 {
		t.Errorf("failed rejection added %d comments, want 0", len(cm.added))
	}
}

func TestOwnComments(t *testing.T) {
	all := []*model.AuditComment{
		{ID: 1, CreatedBy: "auditor-a"},
		{ID: 2, CreatedBy: "team-member"},
		{ID: 3, CreatedBy: "auditor-b"},
		{ID: 4, CreatedBy: "auditor-a"},
		{ID: 5, CreatedBy: "admin"},
	}
	ids := func(cs []*model.AuditComment) []int {
		out := []int{}
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	tests := []struct {
		name  string
		actor *middleware.UserInfo
		want  []int
	}{
		{"auditor sees only their own", &middleware.UserInfo{Subject: "auditor-a"}, []int{1, 4}},
		{"admin sees own plus managed auditors'", &middleware.UserInfo{Subject: "admin", ManagedAuditorUUIDs: []string{"auditor-a"}}, []int{1, 4, 5}},
		{"admin does not see unmanaged auditors", &middleware.UserInfo{Subject: "admin", ManagedAuditorUUIDs: []string{"auditor-a"}}, []int{1, 4, 5}},
		{"admin managing nobody sees only own", &middleware.UserInfo{Subject: "admin"}, []int{5}},
		{"empty subject sees nothing", &middleware.UserInfo{}, []int{}},
		{"no user sees nothing", nil, []int{}},
	}
	for _, tc := range tests {
		got := ids(ownComments(all, tc.actor))
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
				break
			}
		}
	}
}

// listComments: an external auditor (no ViewInternalComments) sees only what
// they wrote; an internal viewer sees the whole thread.
func TestListComments_ExternalAuditorSeesOnlyOwn(t *testing.T) {
	thread := []*model.AuditComment{
		{ID: 1, CreatedBy: "uuid"},                       // the auditor's own rejection reason
		{ID: 2, CreatedBy: "team-member"},                // team reply
		{ID: 3, CreatedBy: "reviewer", IsInternal: true}, // internal reviewer's reason
		{ID: 4, CreatedBy: "other-auditor"},
	}
	cases := []struct {
		name string
		priv map[string]bool
		want int
	}{
		{"external auditor", map[string]bool{privilege.ViewAudits: true, privilege.AddComment: true}, 1},
		{"internal viewer", map[string]bool{privilege.ViewAudits: true, privilege.ViewInternalComments: true}, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &commentHandler{
				svc:        &fakeCommentSvc{list: thread},
				controlSvc: &fakeControlSvc{status: "COMPLETE"},
				directory:  directory.New(nil, 0), // unresolved: names fall back to the uuid
			}
			req := requestAs(t, visAuditorUserID, tc.priv, "/x", nil)
			req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{Subject: "uuid", UserID: visAuditorUserID}))
			rec := httptest.NewRecorder()
			h.listComments(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body %s)", rec.Code, rec.Body)
			}
			var resp model.CommentListResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if len(resp.Items) != tc.want {
				t.Errorf("returned %d comments, want %d", len(resp.Items), tc.want)
			}
			if tc.want == 1 && resp.Items[0].ID != 1 {
				t.Errorf("auditor saw comment %d, want only their own (1)", resp.Items[0].ID)
			}
		})
	}
}
