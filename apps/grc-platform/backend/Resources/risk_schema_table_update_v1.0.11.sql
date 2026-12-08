-- Updated 08/12/2026 (v1.0.11)
--
-- Adds risk_review_completion: one row per register and quarter once a Risk
-- Assigner has completed that quarter's risk review. Additive only — no
-- existing table is altered. Also present in risk_schema.sql.
--
-- The insert IS the claim (as in risk_reminder): the unique key lets exactly
-- one click send the review email. A failed send deletes its row to allow a retry.
-- risk_year/risk_quarter are the quarter REVIEWED, not the quarter it was
-- completed in (a review can be completed up to 14 days after quarter end).
--
-- Rollback: keep risk_review_completion when rolling the application back. It
-- holds the claim that stops a quarter's review email being sent twice, and the
-- completion history; reapplying this migration after a DROP creates an empty
-- table, and re-enabling completion could then email an already-sent quarter
-- again. Drop it only when it is empty, or restore it from a backup before
-- completion is re-enabled. Nothing else reads it.

USE grc_platform;

CREATE TABLE IF NOT EXISTS risk_review_completion (
  id                 BIGINT       NOT NULL AUTO_INCREMENT,
  source_register_id INT          NOT NULL,
  risk_year          INT          NOT NULL,
  risk_quarter       ENUM('Q1','Q2','Q3','Q4') NOT NULL,
  created_at         DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by         VARCHAR(255) NOT NULL COMMENT 'UUID of the Risk Assigner who completed the review',
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_review_completion (source_register_id, risk_year, risk_quarter),
  CONSTRAINT fk_risk_review_completion_register FOREIGN KEY (source_register_id) REFERENCES risk_team(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
