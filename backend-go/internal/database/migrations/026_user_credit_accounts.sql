CREATE TABLE IF NOT EXISTS user_credit_accounts (
    user_id TEXT PRIMARY KEY,
    balance REAL NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE TABLE IF NOT EXISTS user_credit_transactions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('grant', 'debit')),
    amount REAL NOT NULL,
    balance_before REAL NOT NULL,
    balance_after REAL NOT NULL,
    actor_user_id TEXT,
    source_request_log_id TEXT,
    remark TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id),
    FOREIGN KEY (actor_user_id) REFERENCES users(id)
);

CREATE INDEX IF NOT EXISTS idx_user_credit_transactions_user_created
    ON user_credit_transactions(user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_credit_transactions_actor_created
    ON user_credit_transactions(actor_user_id, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_user_credit_transactions_source_request
    ON user_credit_transactions(source_request_log_id)
    WHERE source_request_log_id IS NOT NULL;
