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

import (
	"fmt"
	"strings"
	"time"
)

// ReviewGraceDays is how long after a quarter ends its review can still be
// completed.
const ReviewGraceDays = 14

// Review states of one register's quarter, as the button shows them.
const (
	// ReviewStateAvailable: the window is open, nothing completed, and at least
	// one risk was reassessed — the button is enabled.
	ReviewStateAvailable = "AVAILABLE"
	// ReviewStateBlocked: the window is open but no risk was reassessed in the
	// quarter, so there is nothing to report.
	ReviewStateBlocked = "BLOCKED"
	// ReviewStateCompleted: somebody already completed it.
	ReviewStateCompleted = "COMPLETED"
	// ReviewStateMissed: the window closed without a completion.
	ReviewStateMissed = "MISSED"
)

// ReviewQuarter is one calendar quarter. Calendar quarters (Jan-Mar = Q1) are
// what the Risk Hub already uses everywhere — risk.risk_quarter and the Add
// Risk form — so a review quarter reads the same as a risk's own quarter.
//
// Every boundary is computed in UTC. The database stores DATETIMEs without a
// zone, so a fixed zone is the only way two replicas agree on where a quarter
// starts.
type ReviewQuarter struct {
	Year   int
	Number int // 1..4
}

// ReviewQuarterAt returns the calendar quarter containing t.
func ReviewQuarterAt(t time.Time) ReviewQuarter {
	t = t.UTC()
	return ReviewQuarter{Year: t.Year(), Number: (int(t.Month())-1)/3 + 1}
}

// ParseReviewQuarter builds a quarter from a year and a "Q1".."Q4" label.
func ParseReviewQuarter(year int, label string) (ReviewQuarter, error) {
	if year < 2000 || year > 2200 {
		return ReviewQuarter{}, fmt.Errorf("year %d is out of range", year)
	}
	l := strings.TrimSpace(label)
	if len(l) != 2 || l[0] != 'Q' || l[1] < '1' || l[1] > '4' {
		return ReviewQuarter{}, fmt.Errorf("quarter must be Q1, Q2, Q3 or Q4")
	}
	return ReviewQuarter{Year: year, Number: int(l[1] - '0')}, nil
}

// Label is "Q1".."Q4", the form risk_review_completion.risk_quarter stores.
func (q ReviewQuarter) Label() string { return fmt.Sprintf("Q%d", q.Number) }

// String is "Q4 2026".
func (q ReviewQuarter) String() string { return fmt.Sprintf("Q%d %d", q.Number, q.Year) }

// Start is the quarter's first instant.
func (q ReviewQuarter) Start() time.Time {
	return time.Date(q.Year, time.Month((q.Number-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
}

// EndExclusive is the first instant of the NEXT quarter.
func (q ReviewQuarter) EndExclusive() time.Time { return q.Start().AddDate(0, 3, 0) }

// Next and Previous step one quarter, rolling the year.
func (q ReviewQuarter) Next() ReviewQuarter { return ReviewQuarterAt(q.EndExclusive()) }
func (q ReviewQuarter) Previous() ReviewQuarter {
	return ReviewQuarterAt(q.Start().Add(-time.Nanosecond))
}

// CompletionDeadline is the first instant at which the review can no longer be
// completed: ReviewGraceDays whole days after the quarter ends.
func (q ReviewQuarter) CompletionDeadline() time.Time {
	return q.EndExclusive().AddDate(0, 0, ReviewGraceDays)
}

// LastCompletionDate is the last calendar day the review can be completed, as
// YYYY-MM-DD — what the UI shows as "complete by".
func (q ReviewQuarter) LastCompletionDate() string {
	return q.CompletionDeadline().AddDate(0, 0, -1).Format("2006-01-02")
}

// WindowOpenAt reports whether the review can be completed at now: from the
// quarter's first instant until the grace period after it ends. A quarter that
// has not started cannot be completed early.
func (q ReviewQuarter) WindowOpenAt(now time.Time) bool {
	now = now.UTC()
	return !now.Before(q.Start()) && now.Before(q.CompletionDeadline())
}

// ReviewStateFor decides which of the four states a quarter is in. completed
// wins over everything — a completed quarter stays completed after its window
// closes — then the window, then whether there is anything to report.
func ReviewStateFor(q ReviewQuarter, now time.Time, completed bool, reassessed int) string {
	switch {
	case completed:
		return ReviewStateCompleted
	case !q.WindowOpenAt(now):
		return ReviewStateMissed
	case reassessed == 0:
		return ReviewStateBlocked
	default:
		return ReviewStateAvailable
	}
}

// ReviewCompletion is a recorded completion of one register's quarter.
type ReviewCompletion struct {
	ID               int64
	SourceRegisterID int
	Year             int
	Quarter          string // Q1..Q4
	CreatedBy        string // UUID of the Risk Assigner who completed it
	CreatedAt        time.Time
}

// QuarterlyReassessment is one risk reassessed in a quarter: its latest
// assessment saved in it, with the residual rating before and after. Owner,
// assigner and approver arrive as ids and UUIDs only; names and emails are
// resolved by the caller.
type QuarterlyReassessment struct {
	RiskID            int
	RiskCode          string
	RiskTitle         string
	RiskDescription   string
	ImpactDescription string

	OwnerID                int
	OwnerUUID              string
	AssignerID             int
	AssignerUUID           string
	ManagementApproverID   *int
	ManagementApproverUUID *string

	// AssessedOn is when the assessment was saved. NextReassessmentDate is the
	// date entered in the Reassess dialog (YYYY-MM-DD) — the next due date, not
	// the date of this assessment.
	AssessedOn           time.Time
	NextReassessmentDate string
	Progress             string
	AssessedBy           string // UUID of the assessor

	PreviousRating *int
	PreviousLevel  *string
	NewRating      int
	NewLevel       string
}

// ReviewQuarterStatus is one quarter's state for one register, as the button
// needs it.
type ReviewQuarterStatus struct {
	Year            int
	Quarter         string // Q1..Q4
	State           string
	ReassessedCount int
	// CompleteBy is the last day the review can be completed (YYYY-MM-DD).
	CompleteBy string
	// Completion is set when State is COMPLETED.
	Completion *ReviewCompletion
}

// RegisterReviewStatus is one register's review state: the current quarter,
// and the previous one while it is still within its grace period or was
// missed.
type RegisterReviewStatus struct {
	RegisterID   int
	RegisterName string
	Quarters     []ReviewQuarterStatus
}
