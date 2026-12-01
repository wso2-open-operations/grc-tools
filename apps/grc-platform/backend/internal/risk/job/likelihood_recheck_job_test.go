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

package job

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
)

func utc(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestQuarterBounds(t *testing.T) {
	cases := []struct {
		name               string
		in                 time.Time
		wantStart, wantEnd time.Time
	}{
		{"Jan is Q1", utc(2026, time.January, 15), utc(2026, time.January, 1), utc(2026, time.April, 1)},
		{"Mar is Q1", utc(2026, time.March, 31), utc(2026, time.January, 1), utc(2026, time.April, 1)},
		{"Apr is Q2", utc(2026, time.April, 1), utc(2026, time.April, 1), utc(2026, time.July, 1)},
		{"Sep is Q3", utc(2026, time.September, 30), utc(2026, time.July, 1), utc(2026, time.October, 1)},
		{"Dec is Q4, rolls into next year", utc(2026, time.December, 25), utc(2026, time.October, 1), utc(2027, time.January, 1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, end := quarterBounds(c.in)
			if !start.Equal(c.wantStart) || !end.Equal(c.wantEnd) {
				t.Errorf("quarterBounds(%v) = (%v, %v), want (%v, %v)", c.in, start, end, c.wantStart, c.wantEnd)
			}
		})
	}
}

func TestInRecheckWindow(t *testing.T) {
	quarterEnd := utc(2026, time.April, 1) // end of Q1 2026 (exclusive)

	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"well before window", utc(2026, time.February, 1), false},
		{"exactly at window start (14 days before end)", utc(2026, time.March, 18), true},
		{"one day before window start", utc(2026, time.March, 17), false},
		{"mid-window", utc(2026, time.March, 25), true},
		{"last day of quarter", utc(2026, time.March, 31), true},
		{"exactly at quarter end (next quarter, excluded)", utc(2026, time.April, 1), false},
		{"well after", utc(2026, time.May, 1), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := inRecheckWindow(c.now, quarterEnd); got != c.want {
				t.Errorf("inRecheckWindow(%v, %v) = %v, want %v", c.now, quarterEnd, got, c.want)
			}
		})
	}
}

func TestBuildSuggestRequest(t *testing.T) {
	t.Run("missing category is not ok", func(t *testing.T) {
		detail := &model.RiskDetail{RiskTitle: "t", RiskDescription: "d"}
		_, ok := buildSuggestRequest(detail)
		if ok {
			t.Error("expected ok=false when no category is set")
		}
	})

	t.Run("full detail maps correctly", func(t *testing.T) {
		impact := "serious impact"
		detail := &model.RiskDetail{
			RiskTitle:            "Outdated library",
			RiskDescription:      "CVE-2024-1234 in libfoo",
			ImpactDescription:    &impact,
			SourceRegisterID:     7,
			RiskCategories:       []model.RiskCategory{{ID: 3, Name: "EOL / Unpatched"}},
			ComplianceReferences: []model.ComplianceReference{{ID: 1}, {ID: 2}},
		}
		req, ok := buildSuggestRequest(detail)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if req.Title != "Outdated library" || req.ImpactDescription != "serious impact" {
			t.Errorf("got %+v", req)
		}
		if req.CategoryID != 3 || req.SourceRegisterID != 7 {
			t.Errorf("got %+v", req)
		}
		if len(req.ComplianceReferenceIDs) != 2 {
			t.Errorf("got %+v", req.ComplianceReferenceIDs)
		}
	})
}

func TestRunScheduledDoesNothingWhenDisabled(t *testing.T) {
	called := false
	j := &LikelihoodRecheckJob{
		enabled:    func() bool { return false },
		startDelay: func() time.Duration { called = true; return time.Hour },
	}
	if err := j.RunScheduled(context.Background()); err != nil {
		t.Fatalf("RunScheduled: %v", err)
	}
	if called {
		t.Error("a disabled job must not wait")
	}
}

// Outside the re-check window the job must return at once without waiting;
// inside it, the start delay must be honoured and a cancelled context must
// end the wait. Either branch is valid on any date.
func TestRunScheduledWaitsOnlyInsideWindow(t *testing.T) {
	now := time.Now().UTC()
	_, quarterEnd := quarterBounds(now)
	inWindow := inRecheckWindow(now, quarterEnd)

	called := false
	j := &LikelihoodRecheckJob{
		enabled:    func() bool { return true },
		startDelay: func() time.Duration { called = true; return time.Hour },
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := j.RunScheduled(ctx)

	if !inWindow {
		if err != nil || called {
			t.Errorf("outside the window: want nil error and no wait, got err=%v waited=%v", err, called)
		}
		return
	}
	if !called || !errors.Is(err, context.Canceled) {
		t.Errorf("inside the window: want a wait that ends on cancel, got err=%v waited=%v", err, called)
	}
}

func TestRandomStartDelayIsBounded(t *testing.T) {
	for i := 0; i < 1000; i++ {
		if d := randomStartDelay(); d < 0 || d >= maxStartDelay {
			t.Fatalf("delay %v outside [0, %v)", d, maxStartDelay)
		}
	}
}

// fakeChecker is a likelihoodChecker with canned answers, recording calls.
type fakeChecker struct {
	already    map[int]bool
	suggestErr map[int]error
	score      int

	suggested  []int
	unresolved []int
	noChange   []int
}

func (f *fakeChecker) Suggest(_ context.Context, req model.SuggestLikelihoodRequest) (*model.SuggestLikelihoodResponse, error) {
	f.suggested = append(f.suggested, req.SourceRegisterID)
	if err := f.suggestErr[req.SourceRegisterID]; err != nil {
		return nil, err
	}
	return &model.SuggestLikelihoodResponse{Score: f.score}, nil
}

func (f *fakeChecker) CheckedThisQuarter(_ context.Context, id int, _ time.Time) (bool, error) {
	return f.already[id], nil
}

func (f *fakeChecker) CreateUnresolvedSuggestion(_ context.Context, id int, _ *model.SuggestLikelihoodResponse) error {
	f.unresolved = append(f.unresolved, id)
	return nil
}

func (f *fakeChecker) RecordNoChangeCheck(_ context.Context, id int, _ *model.SuggestLikelihoodResponse) error {
	f.noChange = append(f.noChange, id)
	return nil
}

type fakeLister struct{ ids []int }

func (f fakeLister) List(_ context.Context, _ model.ListRisksFilter) (*model.RiskListPage, error) {
	// A single page: the sweep stops once offset reaches Total.
	page := &model.RiskListPage{Total: len(f.ids)}
	for _, id := range f.ids {
		page.Items = append(page.Items, &model.RiskListItem{ID: id})
	}
	return page, nil
}

// fakeDetails returns a risk whose effective likelihood is 2. The risk id is
// reused as SourceRegisterID so the fake checker can tell requests apart.
type fakeDetails struct{}

func (fakeDetails) GetByID(_ context.Context, id int) (*model.RiskDetail, error) {
	return &model.RiskDetail{
		RiskTitle:        "t",
		RiskDescription:  "d",
		SourceRegisterID: id,
		RiskCategories:   []model.RiskCategory{{ID: 1}},
		EffectiveScore:   &model.RiskScore{Likelihood: 2},
	}, nil
}

func TestRunOnceSweep(t *testing.T) {
	// Per risk id:
	// 1: already checked this quarter -> skipped, no paid call
	// 2: model agrees with the current score -> no-change row
	// 3: model disagrees -> unresolved suggestion
	// 4: gateway error -> skipped, nothing written
	already := map[int]bool{1: true}
	suggestErr := map[int]error{4: errors.New("gateway down")}
	run := func(score int, ids ...int) *fakeChecker {
		c := &fakeChecker{already: already, suggestErr: suggestErr, score: score}
		j := NewLikelihoodRecheckJob(fakeLister{ids}, fakeDetails{}, c, func() bool { return true })
		j.now = func() time.Time { return utc(2026, time.December, 25) }
		if err := j.RunOnce(context.Background()); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
		return c
	}

	t.Run("changed score writes an unresolved suggestion", func(t *testing.T) {
		c := run(3, 1, 3, 4)
		if want := []int{3, 4}; len(c.suggested) != 2 || c.suggested[0] != want[0] || c.suggested[1] != want[1] {
			t.Errorf("suggested = %v, want %v (risk 1 was already checked)", c.suggested, want)
		}
		if len(c.unresolved) != 1 || c.unresolved[0] != 3 {
			t.Errorf("unresolved = %v, want [3] (risk 4 errored)", c.unresolved)
		}
		if len(c.noChange) != 0 {
			t.Errorf("noChange = %v, want none", c.noChange)
		}
	})

	t.Run("unchanged score records a no-change check", func(t *testing.T) {
		c := run(2, 2, 3)
		if len(c.noChange) != 2 || len(c.unresolved) != 0 {
			t.Errorf("noChange = %v unresolved = %v, want two no-change rows", c.noChange, c.unresolved)
		}
	})

	t.Run("outside the window nothing runs", func(t *testing.T) {
		c := &fakeChecker{score: 3}
		j := NewLikelihoodRecheckJob(fakeLister{[]int{3}}, fakeDetails{}, c, func() bool { return true })
		j.now = func() time.Time { return utc(2026, time.November, 1) }
		if err := j.RunOnce(context.Background()); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
		if len(c.suggested) != 0 {
			t.Errorf("suggested = %v, want none outside the window", c.suggested)
		}
	})
}
