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
	"errors"
	"testing"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/repository"
)

// assessmentRepo records the request that reaches the repository.
type assessmentRepo struct {
	repository.RiskAssessmentRepository
	got *domain.CreateRiskAssessmentRequest
}

func (r *assessmentRepo) CreateRiskAssessment(_ context.Context, _ int, req domain.CreateRiskAssessmentRequest) (*domain.RiskAssessment, error) {
	r.got = &req
	return &domain.RiskAssessment{}, nil
}

func validAssessmentRequest(treatment *string) domain.CreateRiskAssessmentRequest {
	return domain.CreateRiskAssessmentRequest{
		Likelihood: 2, Impact: 2, Progress: "ok", ReassessmentDate: "2027-01-01",
		AssessedBy: "u", CreatedBy: "u", TreatmentStrategy: treatment,
	}
}

func TestCreateRiskAssessmentTreatmentStrategy(t *testing.T) {
	t.Run("omitted stays nil", func(t *testing.T) {
		repo := &assessmentRepo{}
		if _, err := NewRiskAssessmentService(repo).CreateRiskAssessment(context.Background(), 1, validAssessmentRequest(nil)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if repo.got.TreatmentStrategy != nil {
			t.Errorf("TreatmentStrategy = %q, want nil", *repo.got.TreatmentStrategy)
		}
	})
	for _, in := range []string{"REMEDIATE", "ACCEPT", "TRANSFER", "AVOID"} {
		t.Run("valid "+in, func(t *testing.T) {
			repo := &assessmentRepo{}
			if _, err := NewRiskAssessmentService(repo).CreateRiskAssessment(context.Background(), 1, validAssessmentRequest(strPtr(in))); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if repo.got.TreatmentStrategy == nil || *repo.got.TreatmentStrategy != in {
				t.Errorf("TreatmentStrategy = %v, want %q", repo.got.TreatmentStrategy, in)
			}
		})
	}
	t.Run("lower case is normalised", func(t *testing.T) {
		repo := &assessmentRepo{}
		if _, err := NewRiskAssessmentService(repo).CreateRiskAssessment(context.Background(), 1, validAssessmentRequest(strPtr("transfer"))); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if *repo.got.TreatmentStrategy != "TRANSFER" {
			t.Errorf("TreatmentStrategy = %q, want TRANSFER", *repo.got.TreatmentStrategy)
		}
	})
	for _, bad := range []string{"MITIGATE", ""} {
		t.Run("rejects "+bad, func(t *testing.T) {
			repo := &assessmentRepo{}
			_, err := NewRiskAssessmentService(repo).CreateRiskAssessment(context.Background(), 1, validAssessmentRequest(strPtr(bad)))
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if repo.got != nil {
				t.Error("repository was called for an invalid value")
			}
		})
	}
}
