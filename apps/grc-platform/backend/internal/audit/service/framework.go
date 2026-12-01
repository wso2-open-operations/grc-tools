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
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/repository"
)

// maxFrameworkNameLength mirrors audit_framework.name VARCHAR(100), which counts
// characters, not bytes.
const maxFrameworkNameLength = 100

// validateFrameworkName trims name and checks it is present and fits the column.
func validateFrameworkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "name is required"}
	}
	if utf8.RuneCountInString(name) > maxFrameworkNameLength {
		return "", &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "name must be 100 characters or fewer"}
	}
	return name, nil
}

// FrameworkService defines business operations for audit frameworks, products,
// and the versioned framework control library.
type FrameworkService interface {
	// ListFrameworks returns frameworks visible to the caller. status is
	// "ACTIVE" (what dropdowns want), "ARCHIVED", or "" for every framework that
	// has not been deleted.
	ListFrameworks(ctx context.Context, scope model.Scope, userID int, scopeTeamIDs []int, status string) ([]*model.AuditFramework, error)
	CreateFramework(ctx context.Context, req model.CreateFrameworkRequest, createdBy string) (*model.AuditFramework, error)
	// UpdateFramework renames and/or archives (status ARCHIVED) / restores
	// (status ACTIVE) a framework. Existing audits are never touched.
	UpdateFramework(ctx context.Context, id int, req model.UpdateFrameworkRequest, updatedBy string) (*model.AuditFramework, error)
	// DeleteFramework soft-deletes (status INACTIVE) a framework that has no
	// audits and no controls; otherwise the data service answers 409 and the
	// caller should archive.
	DeleteFramework(ctx context.Context, id int, deletedBy string) error
	ListProducts(ctx context.Context, scope model.Scope, userID int, scopeTeamIDs []int) ([]*model.AuditProduct, error)
	CreateProduct(ctx context.Context, req model.CreateProductRequest, createdBy string) (*model.AuditProduct, error)
	// FrameworkInScope reports whether frameworkID has at least one audit
	// visible to the caller — used to gate ListFrameworkControls.
	FrameworkInScope(ctx context.Context, frameworkID int, scope model.Scope, userID int, scopeTeamIDs []int) (bool, error)
	ListFrameworkControls(ctx context.Context, frameworkID int) ([]*model.AuditFrameworkControl, error)
	CreateFrameworkControl(ctx context.Context, frameworkID int, req model.CreateFrameworkControlRequest, createdBy string) (*model.AuditFrameworkControl, error)
	// BulkCreateFrameworkControls validates every row before writing any, then
	// creates them in order. A row identical to a control already in the
	// framework is skipped (counted in the second result) so a file can be
	// re-uploaded after a part-way failure; a row that reuses an existing
	// control number with different details, or repeats one earlier in the
	// file, rejects the whole request.
	BulkCreateFrameworkControls(ctx context.Context, frameworkID int, reqs []model.CreateFrameworkControlRequest, createdBy string) (created []*model.AuditFrameworkControl, skipped int, err error)
}

type frameworkService struct {
	frameworkRepo        repository.FrameworkRepository
	productRepo          repository.ProductRepository
	frameworkControlRepo repository.FrameworkControlRepository
}

func NewFrameworkService(frameworkRepo repository.FrameworkRepository, productRepo repository.ProductRepository, frameworkControlRepo repository.FrameworkControlRepository) FrameworkService {
	return &frameworkService{frameworkRepo: frameworkRepo, productRepo: productRepo, frameworkControlRepo: frameworkControlRepo}
}

func (s *frameworkService) ListFrameworks(ctx context.Context, scope model.Scope, userID int, scopeTeamIDs []int, status string) ([]*model.AuditFramework, error) {
	return s.frameworkRepo.List(ctx, scope, userID, scopeTeamIDs, status)
}

// FrameworkInScope reuses List (frameworks are a small reference table) rather
// than adding a dedicated single-ID repo endpoint.
func (s *frameworkService) FrameworkInScope(ctx context.Context, frameworkID int, scope model.Scope, userID int, scopeTeamIDs []int) (bool, error) {
	frameworks, err := s.frameworkRepo.List(ctx, scope, userID, scopeTeamIDs, "")
	if err != nil {
		return false, err
	}
	for _, f := range frameworks {
		if f.ID == frameworkID {
			return true, nil
		}
	}
	return false, nil
}

func (s *frameworkService) CreateFramework(ctx context.Context, req model.CreateFrameworkRequest, createdBy string) (*model.AuditFramework, error) {
	name, err := validateFrameworkName(req.Name)
	if err != nil {
		return nil, err
	}
	req.Name = name
	return s.frameworkRepo.Create(ctx, req, createdBy)
}

func (s *frameworkService) UpdateFramework(ctx context.Context, id int, req model.UpdateFrameworkRequest, updatedBy string) (*model.AuditFramework, error) {
	if req.Name == nil && req.Status == nil {
		return nil, &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "nothing to update"}
	}
	if req.Name != nil {
		name, err := validateFrameworkName(*req.Name)
		if err != nil {
			return nil, err
		}
		req.Name = &name
	}
	if req.Status != nil && *req.Status != "ACTIVE" && *req.Status != "ARCHIVED" {
		return nil, &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "status must be ACTIVE or ARCHIVED"}
	}
	if updatedBy == "" {
		return nil, &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "authenticated user email is missing from token — check Asgardeo app email scope"}
	}
	fw, err := s.frameworkRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if fw == nil {
		return nil, &apierror.Error{StatusCode: http.StatusNotFound, Body: "framework not found"}
	}
	return s.frameworkRepo.Update(ctx, id, req, updatedBy)
}

func (s *frameworkService) DeleteFramework(ctx context.Context, id int, deletedBy string) error {
	if deletedBy == "" {
		return &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "authenticated user email is missing from token — check Asgardeo app email scope"}
	}
	fw, err := s.frameworkRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if fw == nil {
		return &apierror.Error{StatusCode: http.StatusNotFound, Body: "framework not found"}
	}
	return s.frameworkRepo.Delete(ctx, id, deletedBy)
}

func (s *frameworkService) ListProducts(ctx context.Context, scope model.Scope, userID int, scopeTeamIDs []int) ([]*model.AuditProduct, error) {
	return s.productRepo.List(ctx, scope, userID, scopeTeamIDs)
}

func (s *frameworkService) CreateProduct(ctx context.Context, req model.CreateProductRequest, createdBy string) (*model.AuditProduct, error) {
	if req.Name == "" {
		return nil, &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "name is required"}
	}
	return s.productRepo.Create(ctx, req, createdBy)
}

func (s *frameworkService) ListFrameworkControls(ctx context.Context, frameworkID int) ([]*model.AuditFrameworkControl, error) {
	return s.frameworkControlRepo.ListCurrent(ctx, frameworkID)
}

// Column limits of audit_framework_control (see Resources/audit_schema.sql):
// control_number is VARCHAR(60), which counts characters; description and
// evidence_requirement are TEXT, which holds 65,535 bytes. Checked up front so a
// too-long value is a clear 422 rather than a failed insert, which in a bulk
// request would leave earlier rows saved.
const (
	maxFrameworkControlNumberLength = 60
	maxFrameworkControlTextBytes    = 65535
)

// maxBulkFrameworkControls bounds one bulk request. Rows are saved one at a time
// through the data service, so this is kept well under maxBulkControls.
const maxBulkFrameworkControls = 200

// validateFrameworkControl checks one control definition and returns the first
// problem as a plain message, or "" when valid.
func validateFrameworkControl(req model.CreateFrameworkControlRequest) string {
	switch {
	case strings.TrimSpace(req.ControlNumber) == "":
		return "controlNumber is required"
	case utf8.RuneCountInString(strings.TrimSpace(req.ControlNumber)) > maxFrameworkControlNumberLength:
		return fmt.Sprintf("controlNumber must be at most %d characters", maxFrameworkControlNumberLength)
	case strings.TrimSpace(req.Description) == "":
		return "description is required"
	case len(req.Description) > maxFrameworkControlTextBytes:
		return "description is too long"
	case req.EvidenceRequirement != nil && len(*req.EvidenceRequirement) > maxFrameworkControlTextBytes:
		return "evidenceRequirement is too long"
	case req.RequirementType != "DESIGN" && req.RequirementType != "OE":
		return "requirementType must be DESIGN or OE"
	case req.ControlType != "CONFIG" && req.ControlType != "NON_CONFIG":
		return "controlType must be CONFIG or NON_CONFIG"
	case req.Scope != "COMMON" && req.Scope != "PRODUCT_SPECIFIC":
		return "scope must be COMMON or PRODUCT_SPECIFIC"
	}
	return ""
}

func (s *frameworkService) CreateFrameworkControl(ctx context.Context, frameworkID int, req model.CreateFrameworkControlRequest, createdBy string) (*model.AuditFrameworkControl, error) {
	req.ControlNumber = strings.TrimSpace(req.ControlNumber)
	if msg := validateFrameworkControl(req); msg != "" {
		return nil, &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: msg}
	}
	if err := s.requireActiveFramework(ctx, frameworkID); err != nil {
		return nil, err
	}
	return s.frameworkControlRepo.Create(ctx, frameworkID, req, createdBy)
}

// requireActiveFramework 404s an unknown framework and 422s an archived one,
// matching CreateAudit: an archived framework is frozen, so it takes no new
// controls either.
func (s *frameworkService) requireActiveFramework(ctx context.Context, frameworkID int) error {
	fw, err := s.frameworkRepo.GetByID(ctx, frameworkID)
	if err != nil {
		return err
	}
	if fw == nil {
		return &apierror.Error{StatusCode: http.StatusNotFound, Body: "framework not found"}
	}
	if fw.Status != "ACTIVE" {
		return &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "framework is archived"}
	}
	return nil
}

// sameFrameworkControl reports whether a file row restates an existing control
// exactly, which is what a re-upload after a part-way failure looks like.
func sameFrameworkControl(existing *model.AuditFrameworkControl, req model.CreateFrameworkControlRequest) bool {
	ev := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	return strings.TrimSpace(existing.Description) == strings.TrimSpace(req.Description) &&
		ev(existing.EvidenceRequirement) == ev(req.EvidenceRequirement) &&
		existing.RequirementType == req.RequirementType &&
		existing.ControlType == req.ControlType &&
		existing.Scope == req.Scope
}

func (s *frameworkService) BulkCreateFrameworkControls(ctx context.Context, frameworkID int, reqs []model.CreateFrameworkControlRequest, createdBy string) ([]*model.AuditFrameworkControl, int, error) {
	unprocessable := func(msg string) error {
		return &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: msg}
	}
	if len(reqs) == 0 {
		return nil, 0, unprocessable("controls must not be empty")
	}
	if len(reqs) > maxBulkFrameworkControls {
		return nil, 0, unprocessable(fmt.Sprintf("controls must not exceed %d items per request", maxBulkFrameworkControls))
	}
	if err := s.requireActiveFramework(ctx, frameworkID); err != nil {
		return nil, 0, err
	}
	current, err := s.frameworkControlRepo.ListCurrent(ctx, frameworkID)
	if err != nil {
		return nil, 0, err
	}
	existing := make(map[string]*model.AuditFrameworkControl, len(current))
	for _, c := range current {
		existing[strings.ToLower(strings.TrimSpace(c.ControlNumber))] = c
	}
	inFile := make(map[string]struct{}, len(reqs))
	var problems []string
	type row struct {
		n   int // 1-based position in the file
		req model.CreateFrameworkControlRequest
	}
	var toCreate []row
	skipped := 0
	for i := range reqs {
		reqs[i].ControlNumber = strings.TrimSpace(reqs[i].ControlNumber)
		reqs[i].Description = strings.TrimSpace(reqs[i].Description)
		if msg := validateFrameworkControl(reqs[i]); msg != "" {
			problems = append(problems, fmt.Sprintf("row %d: %s", i+1, msg))
			continue
		}
		key := strings.ToLower(reqs[i].ControlNumber)
		if _, dup := inFile[key]; dup {
			problems = append(problems, fmt.Sprintf("row %d: control %q appears more than once in the file", i+1, reqs[i].ControlNumber))
			continue
		}
		inFile[key] = struct{}{}
		if ex, found := existing[key]; found {
			if sameFrameworkControl(ex, reqs[i]) {
				skipped++
				continue
			}
			problems = append(problems, fmt.Sprintf("row %d: control %q already exists in this framework with different details", i+1, reqs[i].ControlNumber))
			continue
		}
		toCreate = append(toCreate, row{n: i + 1, req: reqs[i]})
	}
	if len(problems) > 0 {
		const maxShown = 10
		shown := problems
		if len(shown) > maxShown {
			shown = append(shown[:maxShown:maxShown], fmt.Sprintf("…and %d more", len(problems)-maxShown))
		}
		return nil, 0, unprocessable(strings.Join(shown, "; "))
	}
	created := make([]*model.AuditFrameworkControl, 0, len(toCreate))
	for _, r := range toCreate {
		fc, err := s.frameworkControlRepo.Create(ctx, frameworkID, r.req, createdBy)
		if err != nil {
			if len(created) == 0 {
				return nil, 0, err // nothing saved: the caller maps it (logged, generic 500)
			}
			// Earlier rows are already saved. Keep the data service's error text
			// out of the response, and say how to finish: re-upload the same file,
			// which skips what is already there.
			slog.ErrorContext(ctx, "bulk framework control create failed part-way",
				"frameworkId", frameworkID, "row", r.n, "added", len(created), "err", err)
			return nil, 0, &apierror.Error{
				StatusCode: http.StatusConflict,
				Body: fmt.Sprintf("%d of %d new controls were added before an error stopped the upload at row %d. Upload the same file again: controls already added are skipped.",
					len(created), len(toCreate), r.n),
			}
		}
		created = append(created, fc)
	}
	return created, skipped, nil
}
