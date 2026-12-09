USE grc_platform;

-- External Auditor Admin: new table audit_auditor_admin_member, plus the new role
-- and its privileges. Nothing existing is altered; safe to re-run.
-- Deploy order: run this first, then the Compliance Entity, backend, then frontend.
CREATE TABLE IF NOT EXISTS audit_auditor_admin_member (
  id              INT       NOT NULL AUTO_INCREMENT,
  admin_user_id   INT       NOT NULL,
  auditor_user_id INT       NOT NULL,
  created_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  created_by      INT       NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_auditor_admin_member (admin_user_id, auditor_user_id),
  CONSTRAINT fk_aaam_admin   FOREIGN KEY (admin_user_id)   REFERENCES `user`(id) ON DELETE CASCADE,
  CONSTRAINT fk_aaam_auditor FOREIGN KEY (auditor_user_id) REFERENCES `user`(id) ON DELETE CASCADE,
  CONSTRAINT fk_aaam_created_by FOREIGN KEY (created_by)   REFERENCES `user`(id) ON DELETE SET NULL,
  CONSTRAINT chk_aaam_not_self CHECK (admin_user_id <> auditor_user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- New role
INSERT INTO `role` (role_name, description, module, scope_basis, assignable_user_type, status) VALUES
  ('grc-platform-audit-external-auditor-admin',
   'Audit External Auditor Admin - same as external auditor, and may also act on the controls assigned to the external auditors it manages',
   'AUDIT', NULL, 'EXTERNAL', 'ACTIVE')
ON DUPLICATE KEY UPDATE
  description          = VALUES(description),
  module               = VALUES(module),
  scope_basis          = VALUES(scope_basis),
  assignable_user_type = VALUES(assignable_user_type),
  status               = VALUES(status);

-- Same 4 privileges as grc-platform-audit-external-auditor
INSERT INTO role_privilege (role_id, privilege_id, is_active)
SELECT r.id, p.id, TRUE
FROM   `role` r
JOIN   privilege p ON p.privilege_name IN (
  'AUDIT_VIEW_AUDITS', 'AUDIT_VALIDATE_EVIDENCE', 'AUDIT_SELECT_SAMPLE', 'AUDIT_ADD_COMMENT'
) AND p.status = 'ACTIVE'
WHERE  r.role_name = 'grc-platform-audit-external-auditor-admin'
ON DUPLICATE KEY UPDATE is_active = TRUE;
