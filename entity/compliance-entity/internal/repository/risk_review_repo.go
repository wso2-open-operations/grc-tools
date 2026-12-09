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

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
)

// RiskReviewRepository defines persistence for risk_review_completion and the
// read behind the quarterly review report.
type RiskReviewRepository interface {
	// ClaimRiskReviewCompletion is the atomic claim — see risk_schema.sql's
	// risk_review_completion comment. claimed=false means the quarter was
	// already completed, and existing is that row.
	ClaimRiskReviewCompletion(ctx context.Context, req domain.ClaimRiskReviewCompletionRequest) (id int64, claimed bool, existing *domain.RiskReviewCompletion, err error)
	// ReleaseRiskReviewCompletion deletes a claim whose email failed, so the
	// quarter can be completed again.
	ReleaseRiskReviewCompletion(ctx context.Context, id int64) error
	// ListRiskReviewCompletions returns a register's completions, optionally
	// narrowed to one year and/or quarter (zero year / empty quarter = any).
	ListRiskReviewCompletions(ctx context.Context, registerID, year int, quarter string) ([]domain.RiskReviewCompletion, error)
	// ListQuarterlyReassessments returns, per risk in the register, its latest
	// assessment saved in [from, to).
	ListQuarterlyReassessments(ctx context.Context, registerID int, from, to string) ([]domain.QuarterlyReassessment, error)
}

type riskReviewRepo struct{ db *sql.DB }

// NewRiskReviewRepository constructs a RiskReviewRepository.
func NewRiskReviewRepository(db *sql.DB) RiskReviewRepository {
	return &riskReviewRepo{db: db}
}

// ClaimRiskReviewCompletion inserts the completion row iff none exists for the
// register and quarter (uq_risk_review_completion). The insert IS the claim.
// The id comes straight from the insert with no read-back: it has already
// committed, so a failing read after it would leave a claim nobody knows they
// hold and the quarter completed with no email. Reading the EXISTING row on a
// lost claim is safe — nothing was claimed.
func (r *riskReviewRepo) ClaimRiskReviewCompletion(ctx context.Context, req domain.ClaimRiskReviewCompletionRequest) (int64, bool, *domain.RiskReviewCompletion, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO risk_review_completion (source_register_id, risk_year, risk_quarter, created_by)
		 VALUES (?, ?, ?, ?)`,
		req.SourceRegisterID, req.RiskYear, req.RiskQuarter, req.CreatedBy,
	)
	if err != nil {
		if isDuplicateKey(err) {
			existing, rerr := r.getRiskReviewCompletion(ctx, req.SourceRegisterID, req.RiskYear, req.RiskQuarter)
			if rerr != nil {
				return 0, false, nil, rerr
			}
			return 0, false, existing, nil
		}
		if isFKViolation(err) {
			return 0, false, nil, &apierror.NotFoundError{Msg: fmt.Sprintf("risk register %d not found", req.SourceRegisterID)}
		}
		return 0, false, nil, fmt.Errorf("risk_review_completion.Claim: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, false, nil, fmt.Errorf("risk_review_completion.Claim last insert id: %w", err)
	}
	return id, true, nil, nil
}

// ReleaseRiskReviewCompletion deletes a claim row so the quarter is completable
// again. Every row in the table is a completion claim, so no filter beyond the
// id is needed.
func (r *riskReviewRepo) ReleaseRiskReviewCompletion(ctx context.Context, id int64) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM risk_review_completion WHERE id = ?`, id); err != nil {
		return fmt.Errorf("risk_review_completion.Release: %w", err)
	}
	return nil
}

const riskReviewCompletionColumns = `id, source_register_id, risk_year, risk_quarter, created_by, created_at`

func scanRiskReviewCompletion(s interface{ Scan(...any) error }) (domain.RiskReviewCompletion, error) {
	var c domain.RiskReviewCompletion
	err := s.Scan(&c.ID, &c.SourceRegisterID, &c.RiskYear, &c.RiskQuarter, &c.CreatedBy, &c.CreatedOn)
	return c, err
}

func (r *riskReviewRepo) getRiskReviewCompletion(ctx context.Context, registerID, year int, quarter string) (*domain.RiskReviewCompletion, error) {
	c, err := scanRiskReviewCompletion(r.db.QueryRowContext(ctx,
		`SELECT `+riskReviewCompletionColumns+` FROM risk_review_completion
		 WHERE source_register_id = ? AND risk_year = ? AND risk_quarter = ?`,
		registerID, year, quarter))
	if errors.Is(err, sql.ErrNoRows) {
		// The duplicate key said it exists; it vanished in between, i.e. it was
		// released by a failed send. Report it as unavailable, not as "no row".
		return nil, &apierror.ConflictError{Msg: "the review was being completed by someone else; try again"}
	}
	if err != nil {
		return nil, fmt.Errorf("risk_review_completion.Get: %w", err)
	}
	return &c, nil
}

func (r *riskReviewRepo) ListRiskReviewCompletions(ctx context.Context, registerID, year int, quarter string) ([]domain.RiskReviewCompletion, error) {
	q := `SELECT ` + riskReviewCompletionColumns + ` FROM risk_review_completion WHERE source_register_id = ?`
	args := []any{registerID}
	if year != 0 {
		q += ` AND risk_year = ?`
		args = append(args, year)
	}
	if quarter != "" {
		q += ` AND risk_quarter = ?`
		args = append(args, quarter)
	}
	q += ` ORDER BY risk_year DESC, risk_quarter DESC`

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("risk_review_completion.List: %w", err)
	}
	defer rows.Close()

	out := []domain.RiskReviewCompletion{}
	for rows.Next() {
		c, err := scanRiskReviewCompletion(rows)
		if err != nil {
			return nil, fmt.Errorf("risk_review_completion.List scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("risk_review_completion.List rows: %w", err)
	}
	return out, nil
}

// importedAssessmentMarker is the assessed_by the register migration and the
// bulk importer stamp on the synthetic risk_assessment row they write for a risk
// whose residual differs from its gross score. That row is a record of the
// imported value, not a reassessment, and is stamped with the IMPORT time — so
// counting it would report every imported risk as "reassessed" in the quarter it
// was uploaded. It is left out of the window, but still counts as the previous
// rating (it IS the residual in force before a real reassessment).
const importedAssessmentMarker = migrationEscalationMarker

// quarterlyReassessmentsQuery returns one row per risk that has a REAL
// assessment saved in [from, to), carrying its LATEST one there. Placeholders,
// in order: from, to, imported-assessment marker (the latest-in-window
// subquery), from, imported-assessment marker (the previous-rating subquery),
// register id.
//
// The window is on risk_assessment.created_at — when the assessment was saved —
// not reassessment_date, which the Reassess dialog forces to be today or later
// (it is the next due date), and not risk.risk_quarter, which is the quarter
// the risk was raised in.
//
// The previous rating is the residual score of the last assessment saved BEFORE
// the window — or the import marker saved inside it before this assessment (a
// risk imported and reassessed in the same quarter), falling back to the gross score for a risk first assessed inside
// it. Ties on created_at break on id so "latest" is deterministic.
const quarterlyReassessmentsQuery = `
SELECT r.id, r.risk_code, r.risk_title,
       COALESCE(r.risk_description, ''), COALESCE(r.impact_description, ''),
       r.owner_id, ou.uuid, r.assigner_id, au.uuid, r.management_approver_id, mu.uuid,
       la.created_at, DATE_FORMAT(la.reassessment_date, '%Y-%m-%d'), la.progress, la.assessed_by,
       ps.risk_rating, ps.risk_level, ns.risk_rating, ns.risk_level
FROM risk r
JOIN risk_assessment la ON la.id = (
       SELECT ra.id FROM risk_assessment ra
       WHERE ra.risk_id = r.id AND ra.created_at >= ? AND ra.created_at < ?
         AND ra.assessed_by <> ?
       ORDER BY ra.created_at DESC, ra.id DESC LIMIT 1)
JOIN risk_score ns ON ns.id = la.score_id
LEFT JOIN risk_score ps ON ps.id = COALESCE((
       SELECT rb.score_id FROM risk_assessment rb
       WHERE rb.risk_id = r.id
         AND (rb.created_at < ?
              OR (rb.assessed_by = ? AND rb.created_at < la.created_at))
       ORDER BY rb.created_at DESC, rb.id DESC LIMIT 1), r.gross_score_id)
JOIN ` + "`user`" + ` ou ON ou.id = r.owner_id
JOIN ` + "`user`" + ` au ON au.id = r.assigner_id
LEFT JOIN ` + "`user`" + ` mu ON mu.id = r.management_approver_id
WHERE r.source_register_id = ?
ORDER BY r.risk_code`

func (r *riskReviewRepo) ListQuarterlyReassessments(ctx context.Context, registerID int, from, to string) ([]domain.QuarterlyReassessment, error) {
	rows, err := r.db.QueryContext(ctx, quarterlyReassessmentsQuery, from, to, importedAssessmentMarker, from, importedAssessmentMarker, registerID)
	if err != nil {
		return nil, fmt.Errorf("risk_review.ListQuarterlyReassessments: %w", err)
	}
	defer rows.Close()

	out := []domain.QuarterlyReassessment{}
	for rows.Next() {
		var q domain.QuarterlyReassessment
		var mgrID sql.NullInt64
		var mgrUUID, prevLevel sql.NullString
		var prevRating sql.NullInt64
		if err := rows.Scan(
			&q.RiskID, &q.RiskCode, &q.RiskTitle, &q.RiskDescription, &q.ImpactDescription,
			&q.OwnerID, &q.OwnerUUID, &q.AssignerID, &q.AssignerUUID, &mgrID, &mgrUUID,
			&q.AssessedOn, &q.NextReassessmentDate, &q.Progress, &q.AssessedBy,
			&prevRating, &prevLevel, &q.NewRating, &q.NewLevel,
		); err != nil {
			return nil, fmt.Errorf("risk_review.ListQuarterlyReassessments scan: %w", err)
		}
		if mgrID.Valid {
			id := int(mgrID.Int64)
			q.ManagementApproverID = &id
		}
		if mgrUUID.Valid {
			q.ManagementApproverUUID = &mgrUUID.String
		}
		if prevRating.Valid {
			v := int(prevRating.Int64)
			q.PreviousRating = &v
		}
		if prevLevel.Valid {
			q.PreviousLevel = &prevLevel.String
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("risk_review.ListQuarterlyReassessments rows: %w", err)
	}
	return out, nil
}
