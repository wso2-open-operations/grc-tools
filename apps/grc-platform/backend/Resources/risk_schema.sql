-- =============================================================================
-- GRC Platform — Risk Module — MySQL Schema
-- Run AFTER shared.sql.
-- =============================================================================
--
-- Conventions (aligned with audit module schema):
--   • Primary keys: AUTO_INCREMENT surrogate INT for entity tables,
--     BIGINT for high-volume append-only tables (risk_change_log —
--     same pattern as the audit module's audit_trail).
--   • All FK columns are INT matching their referenced PK type.
--   • created_by / updated_by are VARCHAR(255) NULLable — store actor email.
--   • Roles are NOT stored in the DB — they come from Asgardeo JWT claims.
--   • ENUM values use UPPERCASE throughout this module.
--
-- Shared tables (user, role, privilege, role_privilege) are defined in
-- shared.sql and must already exist before running this file.
--
-- FK ON DELETE policy
--   • Identity refs (user, risk_team)                     ............... RESTRICT
--   • Owning parents (risk → action_plan/step/evidence/…) ............... CASCADE
--   • Optional associations (scores, approvers, plans)    ............... SET NULL
--   • Append-only history (risk_change_log, risk_assessment) → risk ...... RESTRICT
--     Not CASCADE: a history table silently losing its rows whenever its
--     subject is deleted defeats the point of keeping history. RESTRICT
--     rather than the audit module's SET NULL (audit_trail → audit) because
--     risks are never hard-deleted by any code path — only soft-closed via
--     workflow_status — so this is a safety net against an accidental manual
--     DELETE, not a real operational path; RESTRICT gets that without
--     widening risk_id to nullable.
--   • Junction tables (risk_compliance_reference,
--     user_risk_team)                                     ............... CASCADE
--   • Register-template lookups (risk_platform, risk_customer, risk_product,
--     risk_deployment_type) ← detail/junction/sequence rows .............. RESTRICT
--     (values are deactivated, never deleted once used — see that section)
--
-- This file defines the CURRENT table structure only. It carries no
-- conditional `ALTER TABLE` / `information_schema`-guarded backfills for
-- legacy columns (e.g. the old risk_evidence.action_plan_id and
-- risk_escalation lead-column migrations): every database this runs against
-- has already been migrated to the shape below, so none is needed.
-- `CREATE TABLE IF NOT EXISTS` keeps a re-run against an up-to-date database
-- a safe no-op. The one remaining guarded `ALTER TABLE` (fk_action_plan_risk)
-- is not a migration — it resolves the risk_action_plan <-> risk circular FK
-- and is required on a fresh database too. Ship any future migration for an
-- existing database as a separate step, not inline here.
-- =============================================================================

USE grc_platform;

SET FOREIGN_KEY_CHECKS = 0;

-- -----------------------------------------------------------------------------
-- risk_team
-- Represents both source registers (risk origin) and assignment teams.
-- team_type controls how a team appears in UI dropdowns:
--   SOURCE_REGISTER → only in "source register" picker
--   ASSIGNMENT      → only in "assign to team" picker
--   BOTH            → appears in both pickers
-- code is NULL for teams that are never used as source registers (e.g. Legal, HR).
--
-- register_template, on a register, is which fields its risks carry (STANDARD:
-- the original set; AGGREGATED: + Platform; MANAGED_SERVICES:
-- + Customer/Product/Deployment Type/Environment and no Security Compliance
-- Reference). An assignment-only team ignores it, and every team is offered as
-- an assignment team on every register. Fixed once the register has risks — enforced by the
-- application, not here. See RISK_MODULE_DESIGN.md §14.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_team (
  id                INT          NOT NULL AUTO_INCREMENT,
  name              VARCHAR(255) NOT NULL,
  code              VARCHAR(50)  NULL COMMENT 'Short abbreviation used in risk codes, e.g. ASG, CHO, CC; NULL for assignment-only teams',
  description       TEXT         NULL,
  team_type         ENUM('SOURCE_REGISTER','ASSIGNMENT','BOTH') NOT NULL,
  register_template ENUM('STANDARD','AGGREGATED','MANAGED_SERVICES') NOT NULL DEFAULT 'STANDARD',
  status            ENUM('ACTIVE','INACTIVE','REMOVED')         NOT NULL DEFAULT 'ACTIVE',
  created_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by        VARCHAR(255) NULL,
  updated_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by        VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_team_code (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_score
-- Lookup table for all 9 likelihood × impact combinations (1–3 each).
-- Seeded once at schema init via risk_module_data_schema.sql.
-- Levels: rating 1–3 → LOW, 4–6 → MEDIUM, 7–9 → HIGH.
-- Gross score is stored as FK on `risk`. Residual scores are stored in
-- risk_assessment (one row per reassessment, with FK to this table).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_score (
  id          INT         NOT NULL AUTO_INCREMENT,
  likelihood  TINYINT     NOT NULL CHECK (likelihood BETWEEN 1 AND 3),
  impact      TINYINT     NOT NULL CHECK (impact BETWEEN 1 AND 3),
  risk_rating TINYINT     NOT NULL COMMENT 'likelihood × impact (1–9)',
  risk_level  ENUM('LOW','MEDIUM','HIGH') NOT NULL,
  color_code  VARCHAR(20) NOT NULL COMMENT 'Hex colour: #00B050 green / #FF9900 orange / #FF0000 red',
  created_at  DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_score_lh_im (likelihood, impact)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_security_compliance_reference
-- Reference frameworks a risk can be tagged against.
-- Examples: ISO 27001, SOC 2, PCI DSS, HIPAA, Security, Business.
-- Linked to risks via the risk_compliance_reference junction table (many-to-many).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_security_compliance_reference (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  description TEXT         NULL,
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_category
-- Fixed but extensible list of risk categories (e.g. "PII / Sensitive Data
-- Exposure", "Secrets / Credentials"). Seeded once at schema init via
-- risk_module_data_schema.sql. Linked to risks via the risk_category_reference
-- junction table (many-to-many at the schema level — see that table's comment
-- for why "one category per risk" is an application rule, not a DB constraint).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_category (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  description TEXT         NULL,
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  -- Category names are the seed file's natural key: it looks rows up by name to
  -- rename them and to attach categories to seeded risks. Without this key
  -- INSERT IGNORE degrades to a plain INSERT, which let every re-run of the
  -- seed file append a second copy of all nine original categories.
  UNIQUE KEY uq_risk_category_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_register_sequence
-- One row per source register team; tracks the ever-increasing sequence number
-- used to generate risk codes (format: YEAR-TEAMCODE-QUARTER-NNNN).
-- The counter never resets — it increments across years and quarters so every
-- risk code for a given team is globally unique.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_register_sequence (
  risk_team_id         INT NOT NULL COMMENT 'FK to risk_team (source register)',
  last_sequence_number INT NOT NULL DEFAULT 0,
  PRIMARY KEY (risk_team_id),
  CONSTRAINT fk_register_seq_team FOREIGN KEY (risk_team_id) REFERENCES risk_team(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_action_plan
-- Action plan attached to a risk. A risk may have multiple plans:
--   STANDARD   → created by Risk Assigner during registration
--   MANAGEMENT → created by Management as part of an escalation decision
-- action_owner_id is nullable: Compliance assigns the Action Owner after plan
-- creation; it is not required at plan-creation time.
-- NOTE: The FK risk_id → risk(id) is added via ALTER TABLE below to break
-- the circular dependency (risk references risk_action_plan and vice versa).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_action_plan (
  id              INT          NOT NULL AUTO_INCREMENT,
  risk_id         INT          NOT NULL,
  action_owner_id INT          NULL,
  description     TEXT         NULL,
  status          ENUM('PENDING','IN_PROGRESS','COMPLETED') NOT NULL DEFAULT 'PENDING',
  completed_date  DATE         NULL,
  plan_type       ENUM('STANDARD','MANAGEMENT') NOT NULL DEFAULT 'STANDARD',
  created_at      DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by      VARCHAR(255) NULL,
  updated_at      DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by      VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_action_plan_risk (risk_id),
  CONSTRAINT fk_action_plan_owner FOREIGN KEY (action_owner_id) REFERENCES `user`(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk
-- Core entity. Each risk belongs to a source register and is assigned to a team.
--
-- workflow_status is the single source of truth for risk state:
--   DRAFT                              → not yet submitted (reserved)
--   PENDING_RISK_OWNER_APPROVAL        → new risk submitted; awaiting initial Risk Owner approval
--   PENDING_MANAGEMENT_APPROVAL        → HIGH risk; awaiting Management approval (after Owner)
--   PENDING_COMPLIANCE_REVIEW          → awaiting Compliance team approval (after Owner/Management)
--   APPROVED                           → Compliance approved; assigner executing action plan
--   PENDING_OWNER_COMPLETION_APPROVAL  → assigner submitted completion; awaiting Risk Owner sign-off
--   PENDING_COMPLIANCE_CLOSURE         → Risk Owner approved completion; awaiting Compliance closure
--   PENDING_AMENDMENT                  → restricted field edited on APPROVED risk; restarts approval chain
--   PENDING_REVISION                   → rejected at any approval stage; back with assigner for rework
--   ESCALATED                          → escalated to Management (future)
--   CLOSED                             → fully closed
--
-- compliance_approval_by / compliance_approval_date record WHO approved and WHEN
-- (workflow_status alone does not carry this audit detail).
--
-- action_plan_id is nullable — set once the Risk Assigner creates the action plan.
-- Gross score is stored as FK to risk_score (never changes after creation).
-- Residual scores are stored in risk_assessment (one row per reassessment).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk (
  id                       INT           NOT NULL AUTO_INCREMENT,
  risk_year                INT           NOT NULL,
  source_register_id       INT           NOT NULL,
  risk_quarter             ENUM('Q1','Q2','Q3','Q4') NOT NULL,
  risk_code                VARCHAR(50)   NOT NULL COMMENT 'Auto-generated: YEAR-TEAMCODE-QUARTER-NNN, e.g. 2026-ASG-Q2-001',
  risk_title               VARCHAR(500)  NOT NULL,
  risk_description         TEXT          NULL,
  risk_identified_date     DATE          NULL,
  identified_by_type       ENUM('EMPLOYEE','EXTERNAL_PERSON','TOOL') NULL,
  identified_by_name       VARCHAR(255)  NULL,
  assigner_id              INT           NOT NULL,
  owner_id                 INT           NOT NULL,
  management_approver_id   INT           NULL     COMMENT 'Required when the risk is HIGH (whatever the treatment), NULL otherwise. Named by the Risk Assigner; approves PENDING_MANAGEMENT_APPROVAL and PENDING_MANAGEMENT_CLOSURE_APPROVAL, which every HIGH risk passes through',
  impact_description       TEXT          NULL,
  gross_score_id           INT           NULL,
  treatment_strategy       ENUM('REMEDIATE','ACCEPT','TRANSFER','AVOID') NULL,
  risk_acceptor            ENUM('CUSTOMER','WSO2') NULL COMMENT 'Who accepted the risk. NULL until recorded: risks that predate the column carry NULL',
  action_plan_id           INT           NULL,
  assignment_team_id       INT           NOT NULL,
  progress                 TEXT          NULL,
  implementation_date      DATE          NULL COMMENT 'Completion deadline; changes trigger notification',
  reassessment_date        DATE          NULL COMMENT 'Date of next scheduled reassessment',
  compliance_approval_by   INT           NULL,
  compliance_approval_date DATE          NULL,
  git_issue_url            VARCHAR(1000) NULL,
  email_subject            VARCHAR(500)  NULL,
  remarks                  TEXT          NULL,
  workflow_status          ENUM(
                               'DRAFT',
                               'PENDING_RISK_OWNER_APPROVAL',
                               'PENDING_MANAGEMENT_APPROVAL',
                               'PENDING_COMPLIANCE_REVIEW',
                               'APPROVED',
                               'PENDING_OWNER_COMPLETION_APPROVAL',
                               -- HIGH risks need the same management
                               -- sign-off on the way out as on the way in, so
                               -- closure mirrors the creation path.
                               'PENDING_MANAGEMENT_CLOSURE_APPROVAL',
                               'PENDING_COMPLIANCE_CLOSURE',
                               'PENDING_AMENDMENT',
                               'PENDING_REVISION',
                               'ESCALATED',
                               'CLOSED',
                               'CANCELLED'
                           ) NOT NULL DEFAULT 'PENDING_RISK_OWNER_APPROVAL',
  risk_type                ENUM('NEW','UPDATED') NOT NULL DEFAULT 'NEW',
  rejection_comment        TEXT          NULL,
  rejection_stage          VARCHAR(50)   NULL,
  owner_first_approved_at  DATETIME      NULL COMMENT 'Set once when risk owner approves for the first time; never cleared',
  created_at               DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by               VARCHAR(255)  NULL,
  updated_at               DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by               VARCHAR(255)  NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_code (risk_code),
  KEY idx_risk_status    (workflow_status),
  KEY idx_risk_assigner  (assigner_id),
  KEY idx_risk_owner     (owner_id),
  KEY idx_risk_mgmt_approver (management_approver_id),
  KEY idx_risk_source    (source_register_id),
  KEY idx_risk_team      (assignment_team_id),
  CONSTRAINT fk_risk_source_register     FOREIGN KEY (source_register_id)     REFERENCES risk_team(id)        ON DELETE RESTRICT,
  CONSTRAINT fk_risk_assignment_team     FOREIGN KEY (assignment_team_id)     REFERENCES risk_team(id)        ON DELETE RESTRICT,
  CONSTRAINT fk_risk_assigner            FOREIGN KEY (assigner_id)            REFERENCES `user`(id)           ON DELETE RESTRICT,
  CONSTRAINT fk_risk_owner               FOREIGN KEY (owner_id)               REFERENCES `user`(id)           ON DELETE RESTRICT,
  CONSTRAINT fk_risk_management_approver FOREIGN KEY (management_approver_id) REFERENCES `user`(id)           ON DELETE RESTRICT,
  CONSTRAINT fk_risk_compliance_approver FOREIGN KEY (compliance_approval_by)  REFERENCES `user`(id)           ON DELETE SET NULL,
  CONSTRAINT fk_risk_gross_score         FOREIGN KEY (gross_score_id)         REFERENCES risk_score(id)       ON DELETE SET NULL,
  CONSTRAINT fk_risk_action_plan         FOREIGN KEY (action_plan_id)         REFERENCES risk_action_plan(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Resolve circular dependency: risk_action_plan ↔ risk. Guarded on
-- information_schema rather than a bare ALTER: on an existing database this
-- FK was already added the first time this file ran, and MySQL has no
-- `ADD CONSTRAINT IF NOT EXISTS` — re-running the bare form fails with
-- "Error Code: 1826. Duplicate foreign key constraint name" (found running
-- this against staging, 2026-08-21). Same guard pattern as every other
-- migration block in this file.
SET @action_plan_has_risk_fk = (
  SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'risk_action_plan'
    AND CONSTRAINT_NAME = 'fk_action_plan_risk' AND CONSTRAINT_TYPE = 'FOREIGN KEY'
);
SET @add_action_plan_risk_fk_sql = IF(@action_plan_has_risk_fk = 0,
  'ALTER TABLE risk_action_plan '
  'ADD CONSTRAINT fk_action_plan_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE CASCADE',
  'SELECT 1');
PREPARE add_action_plan_risk_fk_stmt FROM @add_action_plan_risk_fk_sql;
EXECUTE add_action_plan_risk_fk_stmt;
DEALLOCATE PREPARE add_action_plan_risk_fk_stmt;


-- -----------------------------------------------------------------------------
-- risk_action_step
-- Individual numbered steps within an action plan.
-- step_no ordering is managed by the application.
-- Action Owner marks steps as completed.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_action_step (
  id             INT          NOT NULL AUTO_INCREMENT,
  plan_id        INT          NOT NULL,
  step_no        INT          NOT NULL,
  description    TEXT         NULL,
  status         ENUM('PENDING','IN_PROGRESS','COMPLETED') NOT NULL DEFAULT 'PENDING',
  completed_date DATE         NULL,
  created_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by     VARCHAR(255) NULL,
  updated_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by     VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_step_plan (plan_id),
  CONSTRAINT fk_step_plan FOREIGN KEY (plan_id) REFERENCES risk_action_plan(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_evidence
-- Files uploaded as evidence for action plan progress or final Risk Owner
-- approval. file_path is the Azure Blob Storage object key (not full URL);
-- the full URL is constructed by the application at read time.
--
-- action_plan_id is NULL for ACTION_PLAN_ATTACHMENT rows uploaded at risk
-- creation (the "Risk Evidence Attachment" section — evidence for the risk as
-- a whole, not any one plan) and set for FINAL_APPROVAL_ATTACHMENT rows, which
-- are always attached to the specific plan being completed ("Risk Action Plan
-- Completion Attachment") — a risk can have more than one STANDARD action
-- plan, so the plan link is what "Complete Action Plan" checks for evidence
-- against, not just the risk.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_evidence (
  id             INT          NOT NULL AUTO_INCREMENT,
  risk_id        INT          NOT NULL,
  action_plan_id INT          NULL,
  file_name      VARCHAR(500) NOT NULL,
  file_path      TEXT         NOT NULL COMMENT 'Azure Blob object key',
  note           TEXT         NULL,
  evidence_type  ENUM('ACTION_PLAN_ATTACHMENT','FINAL_APPROVAL_ATTACHMENT') NOT NULL,
  created_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by     VARCHAR(255) NULL,
  updated_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by     VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_risk_evidence_risk (risk_id),
  KEY idx_risk_evidence_plan (action_plan_id),
  CONSTRAINT fk_risk_evidence_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE CASCADE,
  CONSTRAINT fk_risk_evidence_plan FOREIGN KEY (action_plan_id) REFERENCES risk_action_plan(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_escalation
-- Created automatically by the daily overdue-risk job (compliance-entity
-- internal/job) when an APPROVED risk passes its implementation_date
-- deadline — there is no human-supplied target or reason at creation time.
-- Resolved (status -> RESOLVED) when the linked MANAGEMENT action plan
-- completes, which also reverts the risk from ESCALATED back to APPROVED.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_escalation (
  id                     INT          NOT NULL AUTO_INCREMENT,
  risk_id                INT          NOT NULL,
  new_treatment_strategy VARCHAR(100) NULL,
  action_plan_id         INT          NULL,
  decision               TEXT         NULL COMMENT 'Management/lead comment that returns the risk to the assigner',
  -- Asgardeo ids of the line managers of the risk assigner and the action
  -- plan owner, resolved from the HR entity (via SCIM email->uuid lookup)
  -- once at escalation time and frozen here. A lead need not be a platform
  -- user: they are matched against the caller's identity directly, so the
  -- comment gate and the visibility carve-out both work without provisioning
  -- them first. NULL when HR has no manager on file for that person, or when
  -- the manager's email couldn't be resolved to an Asgardeo account. Leads
  -- are expected to always be WSO2/Asgardeo-provisioned, so no email column
  -- is kept alongside these — see EscalationService.managerOf.
  assigner_lead_uuid      CHAR(36)     NULL,
  action_owner_lead_uuid  CHAR(36)     NULL,
  status                 ENUM('OPEN','RESOLVED') NOT NULL DEFAULT 'OPEN',
  created_at             DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by             VARCHAR(255) NULL,
  updated_at             DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by             VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_escalation_risk (risk_id),
  CONSTRAINT fk_escalation_risk         FOREIGN KEY (risk_id)        REFERENCES risk(id)             ON DELETE CASCADE,
  CONSTRAINT fk_escalation_action_plan  FOREIGN KEY (action_plan_id) REFERENCES risk_action_plan(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_compliance_reference  (junction table)
-- Many-to-many between risk and risk_security_compliance_reference.
-- A single risk can be tagged against multiple compliance frameworks.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_compliance_reference (
  risk_id      INT      NOT NULL,
  reference_id INT      NOT NULL,
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_id, reference_id),
  CONSTRAINT fk_rcr_risk      FOREIGN KEY (risk_id)      REFERENCES risk(id)                              ON DELETE CASCADE,
  CONSTRAINT fk_rcr_reference FOREIGN KEY (reference_id) REFERENCES risk_security_compliance_reference(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_category_reference  (junction table)
-- Many-to-many between risk and risk_category. Genuinely M2M at the schema
-- level — there is deliberately no UNIQUE constraint on risk_id alone, so a
-- risk having more than one category needs no migration later. Today the
-- application enforces exactly one row per risk (single-select dropdown on
-- Add Risk), same shape as risk_compliance_reference above.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_category_reference (
  risk_id     INT      NOT NULL,
  category_id INT      NOT NULL,
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_id, category_id),
  CONSTRAINT fk_rcat_risk     FOREIGN KEY (risk_id)     REFERENCES risk(id)          ON DELETE CASCADE,
  CONSTRAINT fk_rcat_category FOREIGN KEY (category_id) REFERENCES risk_category(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_change_log
-- Field-level audit trail for all changes to a risk record. APPEND-ONLY.
-- HIGH-VOLUME → BIGINT id (same pattern as audit_trail).
-- When restricted fields (implementation_date, treatment_strategy,
-- assignment_team_id, action_steps) are edited on an approved risk, a row is
-- written here with old_value/new_value JSON so diffs can be shown later.
-- created_by is NOT NULL — every audit entry must be attributable to an actor email.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_change_log (
  id            BIGINT       NOT NULL AUTO_INCREMENT,
  risk_id       INT          NOT NULL,
  created_by    VARCHAR(255) NOT NULL,
  -- Field-diff actions (CREATE/UPDATE/DELETE) plus workflow events, mirroring
  -- audit_trail's shape in audit_schema.sql. A diff row fills field_changed
  -- and old_value/new_value; an event row leaves those NULL and puts its
  -- payload in details.
  action        ENUM('CREATE','UPDATE','DELETE',
                     'SUBMIT','APPROVE','REJECT','ESCALATE','COMMENT',
                     'ASSESS','COMPLETE','CLOSE','CANCEL') NOT NULL,
  field_changed VARCHAR(255) NULL,
  old_value     JSON         NULL,
  new_value     JSON         NULL,
  -- Event payload, e.g. {"from":"...","to":"...","role":"Risk Owner"} on an
  -- APPROVE, or {"comment":"..."} on a REJECT. NULL on field-diff rows.
  details       JSON         NULL,
  created_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by    VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_change_log_risk      (risk_id),
  KEY idx_change_log_risk_time (risk_id, created_at),
  CONSTRAINT fk_change_log_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;




-- -----------------------------------------------------------------------------
-- user_risk_team  (junction table)  ** DEPRECATED — pending removal **
--
-- Superseded by user_role_grant (shared.sql), which records a user's role AND
-- the scope it applies in as one row. This table records membership with no
-- role, so it cannot express "Risk Owner in one register, Risk Assigner in
-- another" — the requirement that prompted the migration.
--
-- STILL PRESENT ON PURPOSE, READ-ONLY: the grant backfill reads these rows to
-- derive register-scoped grants (a role carrying an org-wide privilege becomes
-- one GLOBAL grant; any other role becomes one RISK_TEAM grant per membership
-- row here), and GET /users still returns each user's membership for the same
-- reason (e.g. EditRiskDialog's Risk Owner filter). Nothing writes to this
-- table any more — user_repo.go's CreateUser/UpdateUser stopped inserting and
-- deleting rows here once user_role_grant became the write path, so an admin
-- editing risk team membership through this table would get a silent no-op.
-- Dropping the table before the backfill has run and been verified would
-- destroy the only record of who belonged where.
--
-- Remove once the backfill is applied and grant-based scoping is live in every
-- environment.
--
-- Many-to-many between `user` (shared.sql) and risk_team: a user may belong to
-- zero or more risk teams. Both FKs CASCADE — a membership row has no meaning
-- independent of either side, unlike risk_team's other references (risk,
-- risk_register_sequence) which RESTRICT deletion.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS user_risk_team (
  user_id      INT          NOT NULL,
  risk_team_id INT          NOT NULL,
  created_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by   VARCHAR(255) NULL,
  PRIMARY KEY (user_id, risk_team_id),
  CONSTRAINT fk_urt_user FOREIGN KEY (user_id)      REFERENCES `user`(id)  ON DELETE CASCADE,
  CONSTRAINT fk_urt_team FOREIGN KEY (risk_team_id) REFERENCES risk_team(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_assessment
-- One row per residual risk reassessment. Records the updated score, progress
-- notes, and next reassessment date each time a risk is reassessed while in
-- APPROVED status. The gross_score_id on `risk` is immutable; residual
-- score history lives here.
-- assessed_by stores the email of the user who submitted the reassessment.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_assessment (
  id                INT          NOT NULL AUTO_INCREMENT,
  risk_id           INT          NOT NULL,
  score_id          INT          NOT NULL COMMENT 'FK to risk_score (residual score for this assessment)',
  progress          TEXT         NOT NULL,
  reassessment_date DATE         NOT NULL,
  assessed_by       VARCHAR(255) NOT NULL COMMENT 'email of the assessor',
  created_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by        VARCHAR(255) NULL,
  PRIMARY KEY (id),
  KEY idx_risk_assessment_risk      (risk_id),
  KEY idx_risk_assessment_risk_time (risk_id, created_at),
  CONSTRAINT fk_risk_assessment_risk  FOREIGN KEY (risk_id)  REFERENCES risk(id)       ON DELETE RESTRICT,
  CONSTRAINT fk_risk_assessment_score FOREIGN KEY (score_id) REFERENCES risk_score(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- -----------------------------------------------------------------------------
-- risk_reminder
--
-- The due-date reminder job's de-dup log: one row per reminder actually sent
-- for a risk, tier and due date. The insert IS the claim — production runs
-- several backend replicas, each firing its own daily sweep, so the unique key
-- below is what makes exactly one of them send the email. A sweep that loses
-- the race sees a duplicate-key error and skips the item; one whose send then
-- fails deletes its row again so a later run on the same day retries it.
-- Same pattern as audit_notification's reminder claim (audit_schema.sql).
--
-- Keyed per RISK, not per recipient: one reminder email covers every recipient
-- (Risk Assigner, Action Owners, the compliance roles, and the Risk Owner on
-- the due date itself), so there is nothing per-person to record. No recipient
-- columns at all — recipients are resolved fresh at send time.
--
-- due_date_snapshot is the implementation_date the reminder was sent for, so
-- moving the deadline (an approved amendment) starts a fresh set of reminders
-- rather than being suppressed by the old ones.
--
-- ON DELETE CASCADE, like risk_escalation: a reminder log row has no meaning
-- without its risk, and the migration rollback (operations/
-- risk-register-migration/rollback.sql) hard-deletes imported risks.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_reminder (
  id                BIGINT       NOT NULL AUTO_INCREMENT,
  risk_id           INT          NOT NULL,
  reminder_type     ENUM('DUE_IN_15_DAYS','DUE_IN_5_DAYS','DUE_TODAY') NOT NULL,
  due_date_snapshot DATE         NOT NULL COMMENT 'The implementation_date this reminder was sent for',
  created_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by        VARCHAR(255) NULL COMMENT 'Actor that wrote the row; the daily sweep writes system',
  PRIMARY KEY (id),
  -- The de-dup gate. Leftmost column is risk_id, so this also serves every
  -- lookup by risk and no separate index is needed.
  UNIQUE KEY uq_risk_reminder (risk_id, reminder_type, due_date_snapshot),
  CONSTRAINT fk_risk_reminder_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- -----------------------------------------------------------------------------
-- risk_review_completion
--
-- One row per register and quarter once a Risk Assigner has completed that
-- quarter's risk review ("Completed the Risk Review for Qx"). The insert IS the
-- claim, as in risk_reminder: the unique key makes exactly one click send the
-- review email for a register and quarter, however many assigners click or
-- replicas serve it. A send that then fails deletes its row again so the
-- assigner can retry.
--
-- risk_year + risk_quarter name the quarter REVIEWED, not the quarter it was
-- completed in: a review may be completed up to 14 days after its quarter
-- ends, so a row created in January can be for Q4 of the previous year. They
-- are stored, not derived from created_at.
--
-- created_by is the clicking user's UUID; no name or email is stored.
-- ON DELETE RESTRICT: a register with a completion on record is never
-- hard-deleted (registers are deactivated, not deleted).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_review_completion (
  id                 BIGINT       NOT NULL AUTO_INCREMENT,
  source_register_id INT          NOT NULL,
  risk_year          INT          NOT NULL,
  risk_quarter       ENUM('Q1','Q2','Q3','Q4') NOT NULL,
  created_at         DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by         VARCHAR(255) NOT NULL COMMENT 'UUID (Asgardeo sub claim) of the Risk Assigner who completed the review',
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_review_completion (source_register_id, risk_year, risk_quarter),
  CONSTRAINT fk_risk_review_completion_register FOREIGN KEY (source_register_id) REFERENCES risk_team(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- -----------------------------------------------------------------------------
-- risk_ai_suggestion
--
-- One row per AI suggestion shown to a user, for every feature that shares
-- this shape (one suggested value, a confidence, accept-or-override):
-- auto-categorisation, likelihood prediction, and action plan description
-- suggestion. One row per suggestion shown, not per risk — re-requesting a
-- suggestion after editing the form adds a new row rather than overwriting
-- the last one, so full history is kept.
--
-- suggested_value is TEXT, not VARCHAR, so it can hold a full drafted action
-- plan description as well as a short category id or 1-3 likelihood score.
--
-- decided_by stores the actor's UUID (the Asgardeo `sub` claim), the same
-- convention every other created_by/updated_by in this file resolves through
-- SCIM/internal/directory, not a raw email.
--
-- RESTRICT, not CASCADE, same reasoning as risk_change_log/risk_assessment
-- above: a history table silently losing its rows when its subject is
-- deleted defeats the point of keeping history, and risks are never
-- hard-deleted by any code path in this system anyway.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_ai_suggestion (
  id                BIGINT        NOT NULL AUTO_INCREMENT,
  risk_id           INT           NOT NULL,
  feature           ENUM('CATEGORY','LIKELIHOOD','ACTION_PLAN') NOT NULL,
  suggested_value   TEXT          NOT NULL,
  suggested_reason  TEXT          NULL,
  confidence        ENUM('HIGH','MEDIUM','LOW') NULL,
  status            ENUM('SUGGESTED','ACCEPTED','OVERRIDDEN') NOT NULL DEFAULT 'SUGGESTED',
  override_reason   TEXT          NULL,
  decided_by        VARCHAR(255)  NULL COMMENT 'Actor UUID (Asgardeo sub claim) who accepted/overrode the suggestion',
  decided_at        DATETIME      NULL,
  created_at        DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_ras_risk (risk_id),
  KEY idx_ras_feature (feature),
  CONSTRAINT fk_ras_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- =============================================================================
-- Register Templates (RISK_MODULE_DESIGN.md §14)
--
-- The fields a risk carries beyond the core set depend on its source
-- register's risk_team.register_template:
--   AGGREGATED       → Platform (multi)
--   MANAGED_SERVICES → Customer (single), Deployment Type (single),
--                      Product (multi), Environment (multi)
-- STANDARD risks have no rows in any table below.
--
-- Lookup tables (risk_platform, risk_customer, risk_product,
-- risk_deployment_type) are admin-managed reference data. Their rows are
-- deactivated (status INACTIVE), never deleted once a risk uses them: an
-- INACTIVE value drops out of pickers but still renders on existing risks.
-- Every FK to a lookup is therefore RESTRICT — unlike the older junctions'
-- CASCADE to risk_security_compliance_reference — so deleting a used value
-- fails instead of silently stripping it from historical risks. FKs to risk
-- are CASCADE, matching the existing junctions.
--
-- Template rules (which fields a register may carry, which are required) are
-- enforced by the Compliance Entity, which writes a risk and all of its rows
-- here in one transaction. They cannot be expressed as constraints: whether
-- risk_managed_service_detail must exist depends on another table's row.
-- =============================================================================

-- -----------------------------------------------------------------------------
-- risk_platform
-- Platforms an AGGREGATED-template risk can affect. A row with a parent_id is a
-- sub-platform (Ballerina under Integration Platform); one level only, enforced
-- by the application. NULL parent_id is a top-level platform.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_platform (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  parent_id   INT          NULL COMMENT 'Set on a sub-platform: the top-level platform it sits under. NULL for a top-level platform, including every platform that predates the column',
  status      ENUM('ACTIVE','INACTIVE') NOT NULL DEFAULT 'ACTIVE',
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_platform_name (name),
  CONSTRAINT fk_rplat_parent FOREIGN KEY (parent_id) REFERENCES risk_platform(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_customer
-- Managed Services customers. name is what the dropdown shows and may be
-- edited; code is embedded in risk codes ({YEAR}-{TEAM_CODE}-{CUSTOMER_CODE}-
-- {QUARTER}-{SEQ}) and must never change once any risk uses it — risk codes
-- are never regenerated. That freeze is an application rule.
--
-- The CHECK uses REGEXP_LIKE's 'c' (case-sensitive) flag because the column
-- collation is case-insensitive: a plain REGEXP '^[A-Z0-9]' would accept
-- lowercase. The same collation makes uq_risk_customer_code case-insensitive,
-- which is wanted: ABC and abc must not both exist.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_customer (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  code        VARCHAR(12)  NOT NULL COMMENT 'A-Z/0-9, embedded in risk codes; frozen once used',
  status      ENUM('ACTIVE','INACTIVE') NOT NULL DEFAULT 'ACTIVE',
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_customer_name (name),
  UNIQUE KEY uq_risk_customer_code (code),
  CONSTRAINT chk_risk_customer_code CHECK (REGEXP_LIKE(code, '^[A-Z0-9]{1,12}$', 'c'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_product
-- Products a MANAGED_SERVICES risk can affect. Independent of customer: no
-- customer→product mapping (one can be added later without touching risks).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_product (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  status      ENUM('ACTIVE','INACTIVE') NOT NULL DEFAULT 'ACTIVE',
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_product_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_deployment_type
-- Deployment types for MANAGED_SERVICES risks (one per risk).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_deployment_type (
  id          INT          NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  status      ENUM('ACTIVE','INACTIVE') NOT NULL DEFAULT 'ACTIVE',
  created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by  VARCHAR(255) NULL,
  updated_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by  VARCHAR(255) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_risk_deployment_type_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_managed_service_detail
-- The single-valued MANAGED_SERVICES fields, one row per MS risk. A 1:1
-- extension table rather than nullable columns on risk: risk is the large,
-- hot table, and every non-MS risk would carry always-NULL columns.
-- customer_id is locked after creation (it is part of the risk code) —
-- an application rule.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_managed_service_detail (
  risk_id            INT          NOT NULL,
  customer_id        INT          NOT NULL,
  deployment_type_id INT          NOT NULL,
  created_at         DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by         VARCHAR(255) NULL,
  updated_at         DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  updated_by         VARCHAR(255) NULL,
  PRIMARY KEY (risk_id),
  KEY idx_rmsd_customer        (customer_id),
  KEY idx_rmsd_deployment_type (deployment_type_id),
  CONSTRAINT fk_rmsd_risk            FOREIGN KEY (risk_id)            REFERENCES risk(id)                 ON DELETE CASCADE,
  CONSTRAINT fk_rmsd_customer        FOREIGN KEY (customer_id)        REFERENCES risk_customer(id)        ON DELETE RESTRICT,
  CONSTRAINT fk_rmsd_deployment_type FOREIGN KEY (deployment_type_id) REFERENCES risk_deployment_type(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_platform_reference  (junction table)
-- Many-to-many between an AGGREGATED risk and risk_platform (at least one,
-- enforced by the application).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_platform_reference (
  risk_id     INT      NOT NULL,
  platform_id INT      NOT NULL,
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_id, platform_id),
  KEY idx_rplat_platform (platform_id),
  CONSTRAINT fk_rplat_risk     FOREIGN KEY (risk_id)     REFERENCES risk(id)          ON DELETE CASCADE,
  CONSTRAINT fk_rplat_platform FOREIGN KEY (platform_id) REFERENCES risk_platform(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_team_platform  (junction table)
-- The platforms and sub-platforms an AGGREGATED register offers on Add Risk.
-- A register with no rows offers every active platform. Which rows may exist
-- (AGGREGATED registers only; a sub-platform needs its parent listed) is
-- enforced by the Compliance Entity.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_team_platform (
  risk_team_id INT      NOT NULL,
  platform_id  INT      NOT NULL,
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_team_id, platform_id),
  KEY idx_rtplat_platform (platform_id),
  CONSTRAINT fk_rtplat_team     FOREIGN KEY (risk_team_id) REFERENCES risk_team(id)     ON DELETE RESTRICT,
  CONSTRAINT fk_rtplat_platform FOREIGN KEY (platform_id)  REFERENCES risk_platform(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_product_reference  (junction table)
-- Many-to-many between a MANAGED_SERVICES risk and risk_product (at least
-- one, enforced by the application).
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_product_reference (
  risk_id     INT      NOT NULL,
  product_id  INT      NOT NULL,
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_id, product_id),
  KEY idx_rprod_product (product_id),
  CONSTRAINT fk_rprod_risk    FOREIGN KEY (risk_id)    REFERENCES risk(id)         ON DELETE CASCADE,
  CONSTRAINT fk_rprod_product FOREIGN KEY (product_id) REFERENCES risk_product(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_environment_reference  (junction table)
-- Environments a MANAGED_SERVICES risk affects (at least one, enforced by the
-- application). The values are fixed, so they are an ENUM rather than a
-- lookup table.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_environment_reference (
  risk_id     INT      NOT NULL,
  environment ENUM('PRODUCTION','NON_PRODUCTION','DR') NOT NULL,
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (risk_id, environment),
  KEY idx_renv_environment (environment),
  CONSTRAINT fk_renv_risk FOREIGN KEY (risk_id) REFERENCES risk(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


-- -----------------------------------------------------------------------------
-- risk_customer_sequence
-- Risk-code counter for MANAGED_SERVICES registers, one row per (register,
-- customer): BANKONESUB's risks number 0001, 0002, … regardless of other
-- customers. Same never-reset, lock-then-bump pattern as
-- risk_register_sequence, which these registers do not use.
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS risk_customer_sequence (
  risk_team_id         INT NOT NULL COMMENT 'FK to risk_team (source register)',
  customer_id          INT NOT NULL,
  last_sequence_number INT NOT NULL DEFAULT 0,
  PRIMARY KEY (risk_team_id, customer_id),
  KEY idx_rcs_customer (customer_id),
  CONSTRAINT fk_rcs_team     FOREIGN KEY (risk_team_id) REFERENCES risk_team(id)     ON DELETE RESTRICT,
  CONSTRAINT fk_rcs_customer FOREIGN KEY (customer_id)  REFERENCES risk_customer(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;


SET FOREIGN_KEY_CHECKS = 1;
