-- 041-P2: read-only platform observer for operations duty.

ALTER TABLE users DROP CONSTRAINT users_platform_role_check;
ALTER TABLE users ADD CONSTRAINT users_platform_role_check
 CHECK (platform_role IN ('none','admin','finance_operator','finance_approver','platform_observer'));
