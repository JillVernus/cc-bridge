ALTER TABLE channels ADD COLUMN degrade_check TEXT;
ALTER TABLE request_logs ADD COLUMN degrade_check TEXT;
ALTER TABLE request_logs ADD COLUMN upstream_account TEXT;
