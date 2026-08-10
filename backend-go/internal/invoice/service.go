package invoice

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

const maxCreditAmountCents int64 = 99_999_999_999

const defaultPrivateTemplateDir = ".config/invoice"

var (
	ErrInvalidAmount     = errors.New("credit amount must be a positive whole number")
	ErrInvoiceNotFound   = errors.New("invoice not found")
	ErrSequenceExhausted = errors.New("daily invoice sequence is exhausted")
)

//go:embed template.sample.html
var templateFiles embed.FS

var hongKongLocation = time.FixedZone("Hong Kong", 8*60*60)

type Invoice struct {
	InvoiceNumber string    `json:"invoiceNumber"`
	UserID        string    `json:"userId"`
	Username      string    `json:"username,omitempty"`
	CreditAmount  string    `json:"creditAmount"`
	IssuedAt      time.Time `json:"issuedAt"`
	renderedHTML  string
}

type Service struct {
	db       database.DB
	template *template.Template
	assets   map[string][]byte
	now      func() time.Time
}

func NewService(db database.DB) (*Service, error) {
	invoiceTemplate, err := template.ParseFS(templateFiles, "template.sample.html")
	if err != nil {
		return nil, fmt.Errorf("parse invoice template: %w", err)
	}
	return &Service{db: db, template: invoiceTemplate, now: time.Now}, nil
}

func NewServiceWithTemplateDir(db database.DB, dir string) (*Service, error) {
	if strings.TrimSpace(dir) == "" {
		if _, err := os.Stat(filepath.Join(defaultPrivateTemplateDir, "invoice-template.html")); errors.Is(err, os.ErrNotExist) {
			return NewService(db)
		} else if err != nil {
			return nil, fmt.Errorf("check private invoice template: %w", err)
		}
		dir = defaultPrivateTemplateDir
	}

	templatePath := filepath.Join(dir, "invoice-template.html")
	invoiceTemplate, err := template.ParseFiles(templatePath)
	if err != nil {
		return nil, fmt.Errorf("parse private invoice template %q: %w", templatePath, err)
	}

	assets := make(map[string][]byte, 2)
	for name, path := range map[string]string{
		"logo.png":  filepath.Join(dir, "assets", "image2.png"),
		"stamp.png": filepath.Join(dir, "assets", "image1.png"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read private invoice asset %q: %w", path, err)
		}
		assets[name] = data
	}

	return &Service{db: db, template: invoiceTemplate, assets: assets, now: time.Now}, nil
}

func (s *Service) Issue(ctx context.Context, userID, rawCreditAmount string) (*Invoice, error) {
	amountCents, err := parseCreditAmount(rawCreditAmount)
	if err != nil {
		return nil, err
	}

	issuedAt := s.now().UTC()
	invoiceDate := issuedAt.In(hongKongLocation)
	dateKey := invoiceDate.Format("20060102")
	amount := formatCreditAmount(amountCents)
	var issued *Invoice

	err = database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		var sequence int
		err := tx.QueryRowContext(ctx, `
			INSERT INTO invoice_daily_sequences (invoice_date, last_sequence)
			VALUES (?, 1)
			ON CONFLICT (invoice_date) DO UPDATE
			SET last_sequence = invoice_daily_sequences.last_sequence + 1
			WHERE invoice_daily_sequences.last_sequence < 99
			RETURNING last_sequence`, dateKey).Scan(&sequence)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSequenceExhausted
		}
		if err != nil {
			return fmt.Errorf("allocate invoice number: %w", err)
		}

		issued = &Invoice{
			InvoiceNumber: fmt.Sprintf("I%s%02d", dateKey, sequence),
			UserID:        userID,
			CreditAmount:  amount,
			IssuedAt:      issuedAt,
		}

		var rendered bytes.Buffer
		if err := s.template.Execute(&rendered, struct {
			InvoiceNumber  string
			InvoiceDate    string
			CreditQuantity string
			CreditAmount   string
		}{
			InvoiceNumber:  issued.InvoiceNumber,
			InvoiceDate:    invoiceDate.Format("02 Jan 2006"),
			CreditQuantity: formatCreditQuantity(amountCents),
			CreditAmount:   amount,
		}); err != nil {
			return fmt.Errorf("render invoice: %w", err)
		}
		issued.renderedHTML = rendered.String()

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO invoices (invoice_number, user_id, credit_amount_cents, issued_at, rendered_html)
			VALUES (?, ?, ?, ?, ?)`,
			issued.InvoiceNumber, issued.UserID, amountCents, issued.IssuedAt, issued.renderedHTML,
		); err != nil {
			return fmt.Errorf("store invoice: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return issued, nil
}

func (s *Service) List(ctx context.Context, userID string, includeAll bool) ([]Invoice, error) {
	query := `
		SELECT i.invoice_number, i.user_id, COALESCE(u.username, ''), i.credit_amount_cents, i.issued_at
		FROM invoices i
		LEFT JOIN users u ON u.id = i.user_id`
	args := []any{}
	if !includeAll {
		query += " WHERE i.user_id = ?"
		args = append(args, userID)
	}
	query += " ORDER BY i.issued_at DESC, i.invoice_number DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list invoices: %w", err)
	}
	defer rows.Close()

	invoices := []Invoice{}
	for rows.Next() {
		var item Invoice
		var amountCents int64
		if err := rows.Scan(&item.InvoiceNumber, &item.UserID, &item.Username, &amountCents, &item.IssuedAt); err != nil {
			return nil, fmt.Errorf("scan invoice: %w", err)
		}
		item.CreditAmount = formatCreditAmount(amountCents)
		invoices = append(invoices, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list invoices rows: %w", err)
	}
	return invoices, nil
}

func (s *Service) GetHTML(ctx context.Context, invoiceNumber, userID string, includeAll bool) (string, error) {
	query := "SELECT rendered_html FROM invoices WHERE invoice_number = ?"
	args := []any{invoiceNumber}
	if !includeAll {
		query += " AND user_id = ?"
		args = append(args, userID)
	}

	var renderedHTML string
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&renderedHTML); errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvoiceNotFound
	} else if err != nil {
		return "", fmt.Errorf("get invoice: %w", err)
	}
	return renderedHTML, nil
}

func (s *Service) Asset(name string) ([]byte, bool) {
	data, ok := s.assets[name]
	return data, ok
}

func parseCreditAmount(raw string) (int64, error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) > 2 || parts[0] == "" || !allDigits(parts[0]) {
		return 0, ErrInvalidAmount
	}

	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > maxCreditAmountCents/100 {
		return 0, ErrInvalidAmount
	}

	fraction := int64(0)
	if len(parts) == 2 {
		if len(parts[1]) < 1 || len(parts[1]) > 2 || !allDigits(parts[1]) {
			return 0, ErrInvalidAmount
		}
		fraction = int64(parts[1][0]-'0') * 10
		if len(parts[1]) == 2 {
			fraction += int64(parts[1][1] - '0')
		}
	}

	cents := whole*100 + fraction
	if cents <= 0 || cents > maxCreditAmountCents || cents%100 != 0 {
		return 0, ErrInvalidAmount
	}
	return cents, nil
}

func allDigits(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func formatCreditQuantity(cents int64) string {
	return formatThousands(cents / 100)
}

func formatCreditAmount(cents int64) string {
	return fmt.Sprintf("%s.%02d", formatThousands(cents/100), cents%100)
}

func formatThousands(value int64) string {
	whole := strconv.FormatInt(value, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return whole
}
