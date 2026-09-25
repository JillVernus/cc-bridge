-- Migration 031: per-channel concurrency limit with an optional wait queue
-- max_concurrent: max in-flight requests (0 = unlimited)
-- concurrency_queue_timeout: max seconds to wait for a slot (0 = default)

ALTER TABLE channels ADD COLUMN max_concurrent INTEGER DEFAULT 0;
ALTER TABLE channels ADD COLUMN concurrency_queue_enabled BOOLEAN DEFAULT 0;
ALTER TABLE channels ADD COLUMN concurrency_queue_timeout INTEGER DEFAULT 0;
