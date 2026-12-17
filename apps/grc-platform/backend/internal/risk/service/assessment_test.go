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
	"net/http"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/repository"
)

type assessRepoStub struct {
	repository.RiskAssessmentRepository
	got *model.CreateAssessmentRequest
}

func (r *assessRepoStub) Create(_ context.Context, _ int, req model.CreateAssessmentRequest, _ string) (*model.RiskAssessment, error) {
	r.got = &req
	return &model.RiskAssessment{}, nil
}

func TestAssessmentCreateTreatmentStrategy(t *testing.T) {
	str := func(v string) *string { return &v }
	base := func(ts *string) model.CreateAssessmentRequest {
		return model.CreateAssessmentRequest{
			Likelihood: 2, Impact: 2, Progress: "ok", ReassessmentDate: "2027-01-01", TreatmentStrategy: ts,
		}
	}
	t.Run("omitted stays nil", func(t *testing.T) {
		repo := &assessRepoStub{}
		if _, err := NewRiskAssessmentService(repo).Create(context.Background(), 1, base(nil), "u"); err != nil {
			t.Fatal(err)
		}
		if repo.got.TreatmentStrategy != nil {
			t.Errorf("got %q, want nil", *repo.got.TreatmentStrategy)
		}
	})
	t.Run("lower case is normalised", func(t *testing.T) {
		repo := &assessRepoStub{}
		if _, err := NewRiskAssessmentService(repo).Create(context.Background(), 1, base(str("avoid")), "u"); err != nil {
			t.Fatal(err)
		}
		if *repo.got.TreatmentStrategy != "AVOID" {
			t.Errorf("got %q, want AVOID", *repo.got.TreatmentStrategy)
		}
	})
	for _, bad := range []string{"MITIGATE", ""} {
		t.Run("rejects "+bad, func(t *testing.T) {
			repo := &assessRepoStub{}
			_, err := NewRiskAssessmentService(repo).Create(context.Background(), 1, base(str(bad)), "u")
			ae, ok := err.(*apierror.Error)
			if !ok || ae.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("err = %v, want 422", err)
			}
			if repo.got != nil {
				t.Error("repository was called for an invalid value")
			}
		})
	}
}
