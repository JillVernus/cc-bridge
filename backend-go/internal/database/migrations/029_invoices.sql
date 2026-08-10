CREATE TABLE IF NOT EXISTS invoice_daily_sequences (
    invoice_date TEXT PRIMARY KEY,
    last_sequence INTEGER NOT NULL CHECK (last_sequence BETWEEN 1 AND 99)
);

CREATE TABLE IF NOT EXISTS invoices (
    invoice_number TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    credit_amount_cents BIGINT NOT NULL CHECK (credit_amount_cents > 0),
    issued_at DATETIME NOT NULL,
    rendered_html TEXT NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE INDEX IF NOT EXISTS idx_invoices_user_issued
    ON invoices(user_id, issued_at DESC);
