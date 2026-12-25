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
	ErrSelfIssueLimit    = errors.New("daily self-issue limit reached; please try again tomorrow or contact an administrator")
)

//go:embed template.sample.html
var templateFiles embed.FS

var hongKongLocation = time.FixedZone("Hong Kong", 8*60*60)

type Invoice struct {
	InvoiceNumber     string    `json:"invoiceNumber"`
	UserID            string    `json:"userId"`
	Username          string    `json:"username,omitempty"`
	CreditQuantity    string    `json:"creditQuantity"`
	CreditAmount      string    `json:"creditAmount"`
	Currency          string    `json:"currency"`
	CurrencyPerCredit string    `json:"currencyPerCredit"`
	IssuedAt          time.Time `json:"issuedAt"`
	renderedHTML      string
}

type Service struct {
	db              database.DB
	template        *template.Template
	builtinTemplate *template.Template
	assets          map[string][]byte
	now             func() time.Time
}

type renderData struct {
	InvoiceNumber             string
	InvoiceDate               string
	CreditQuantity            string
	CreditAmount              string
	Currency                  string
	CurrencyPrefix            string
	CurrencyPerCredit         string
	CurrencyPerCreditDisplay  string
	ShowConversionRate        bool
	ProviderName              string
	PaymentMethod             string
	BankName                  string
	BankCode                  string
	BranchCode                string
	AccountNumber             string
	AccountHolder             string
	HasBankDetails            bool
	OnlinePaymentURL          string
	OnlinePaymentMessageLines []string
	QRSrcAttr                 template.HTMLAttr
	HasOnlinePayment          bool
	CustomerName              string
	CustomerAddressLines      []string
	CustomerAttn              string
	ProviderTermName          string
	CustomerTermName          string
	LogoSrcAttr               template.HTMLAttr
	StampSrcAttr              template.HTMLAttr
}

func NewService(db database.DB) (*Service, error) {
	invoiceTemplate, err := template.ParseFS(templateFiles, "template.sample.html")
	if err != nil {
		return nil, fmt.Errorf("parse invoice template: %w", err)
	}
	return &Service{
		db:              db,
		template:        invoiceTemplate,
		builtinTemplate: invoiceTemplate,
		now:             time.Now,
	}, nil
}

func NewServiceWithTemplateDir(db database.DB, dir string) (*Service, error) {
	builtinTemplate, err := template.ParseFS(templateFiles, "template.sample.html")
	if err != nil {
		return nil, fmt.Errorf("parse builtin invoice template: %w", err)
	}

	if strings.TrimSpace(dir) == "" {
		if _, err := os.Stat(filepath.Join(defaultPrivateTemplateDir, "invoice-template.html")); errors.Is(err, os.ErrNotExist) {
			return &Service{
				db:              db,
				template:        builtinTemplate,
				builtinTemplate: builtinTemplate,
				now:             time.Now,
			}, nil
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

	return &Service{
		db:              db,
		template:        invoiceTemplate,
		builtinTemplate: builtinTemplate,
		assets:          assets,
		now:             time.Now,
	}, nil
}

// maxDailySelfIssue is how many invoices a user may have for one day before self-issue is refused.
// All users and admins share 99 invoice numbers per day, so none may take them all.
const maxDailySelfIssue = 5

func (s *Service) Issue(ctx context.Context, userID, rawCreditAmount string) (*Invoice, error) {
	return s.issue(ctx, userID, rawCreditAmount, false)
}

func (s *Service) IssueForSelf(ctx context.Context, userID, rawCreditAmount string) (*Invoice, error) {
	return s.issue(ctx, userID, rawCreditAmount, true)
}

func (s *Service) issue(ctx context.Context, rawUserID, rawCreditAmount string, isSelfIssue bool) (*Invoice, error) {
	userID := strings.TrimSpace(rawUserID)
	if userID == "" {
		return nil, ErrTargetUserRequired
	}
	creditCents, err := parseCreditAmount(rawCreditAmount)
	if err != nil {
		return nil, err
	}

	issuedAt := s.now().UTC()
	invoiceDate := issuedAt.In(hongKongLocation)
	dateKey := invoiceDate.Format("20060102")
	creditQuantity := formatCreditQuantity(creditCents)
	var issued *Invoice

	err = database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		snapshot, err := loadInvoiceSnapshot(ctx, tx)
		if err != nil {
			return err
		}
		if isSelfIssue && !snapshot.provider.AllowUserSelfIssue {
			return ErrUserSelfIssueDisabled
		}
		userBilling, err := loadUserBillingFromQueryer(ctx, tx, userID)
		if err != nil {
			return err
		}
		if userBilling.Role != "user" {
			return ErrInvalidTargetUser
		}

		rateCanonical, rateMicros := snapshot.provider.effectiveCurrencyPerCredit()
		totalAmountCents, err := calculateInvoiceTotalCents(creditCents, rateMicros)
		if err != nil {
			return err
		}

		var sequence int
		err = tx.QueryRowContext(ctx, `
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
		if isSelfIssue {
			// Checked after the allocation, whose row lock makes concurrent requests take turns.
			// Refusing rolls the number back.
			var issuedToday int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM invoices WHERE user_id = ? AND invoice_number LIKE ?`,
				userID, "I"+dateKey+"%").Scan(&issuedToday); err != nil {
				return fmt.Errorf("count invoices issued today: %w", err)
			}
			if issuedToday >= maxDailySelfIssue {
				return ErrSelfIssueLimit
			}
		}

		amount := formatCreditAmount(totalAmountCents)
		issued = &Invoice{
			InvoiceNumber:     fmt.Sprintf("I%s%02d", dateKey, sequence),
			UserID:            userID,
			Username:          userBilling.Username,
			CreditQuantity:    creditQuantity,
			CreditAmount:      amount,
			CurrencyPerCredit: rateCanonical,
			IssuedAt:          issuedAt,
		}

		hasActivePaymentAsset := snapshot.provider.effectivePaymentMethod() == PaymentMethodOnline && snapshot.qr != nil
		providerConfigured := !snapshot.provider.isEmpty() || snapshot.logo != nil || snapshot.stamp != nil || hasActivePaymentAsset
		tmpl := s.template
		if providerConfigured && s.builtinTemplate != nil {
			tmpl = s.builtinTemplate
		}
		dbConfigured := providerConfigured || (tmpl == s.builtinTemplate && userBilling.hasBillingFields())

		data := buildRenderData(
			issued.InvoiceNumber,
			invoiceDate.Format("02 Jan 2006"),
			creditQuantity,
			amount,
			snapshot,
			userBilling,
			dbConfigured,
		)
		issued.Currency = data.Currency

		var rendered bytes.Buffer
		if err := tmpl.Execute(&rendered, data); err != nil {
			return fmt.Errorf("render invoice: %w", err)
		}
		issued.renderedHTML = rendered.String()

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO invoices (invoice_number, user_id, credit_amount_cents, total_amount_cents, currency, currency_per_credit, issued_at, rendered_html)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			issued.InvoiceNumber, issued.UserID, creditCents, totalAmountCents, issued.Currency, issued.CurrencyPerCredit, issued.IssuedAt, issued.renderedHTML,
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
		SELECT i.invoice_number, i.user_id, COALESCE(u.username, ''),
			i.credit_amount_cents,
			COALESCE(i.total_amount_cents, i.credit_amount_cents),
			COALESCE(NULLIF(i.currency, ''), 'HKD'),
			COALESCE(NULLIF(i.currency_per_credit, ''), '1'),
			i.issued_at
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
		var creditCents int64
		var totalAmountCents int64
		var rawRate string
		if err := rows.Scan(&item.InvoiceNumber, &item.UserID, &item.Username, &creditCents, &totalAmountCents, &item.Currency, &rawRate, &item.IssuedAt); err != nil {
			return nil, fmt.Errorf("scan invoice: %w", err)
		}
		item.CreditQuantity = formatCreditQuantity(creditCents)
		item.CreditAmount = formatCreditAmount(totalAmountCents)
		if canonicalRate, _, err := parseCurrencyPerCredit(rawRate); err == nil {
			item.CurrencyPerCredit = canonicalRate
		} else {
			item.CurrencyPerCredit = DefaultCurrencyPerCredit
		}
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
