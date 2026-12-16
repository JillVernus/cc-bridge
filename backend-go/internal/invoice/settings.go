package invoice

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/JillVernus/cc-bridge/internal/database"
)

const (
	invoiceSettingsCategory = "invoice"
	providerSettingsKey     = "invoice_provider_settings"
	logoAssetKey            = "invoice_asset_logo"
	stampAssetKey           = "invoice_asset_stamp"
	qrAssetKey              = "invoice_asset_qr"

	AssetKindLogo  = "logo"
	AssetKindStamp = "stamp"
	AssetKindQR    = "qr"

	PaymentMethodBank              = "bank"
	PaymentMethodOnline            = "online"
	DefaultCurrency                = "HKD"
	DefaultCurrencyPerCredit       = "1"
	currencyRateScale              = int64(1_000_000)
	defaultCurrencyPerCreditMicros = currencyRateScale
	maxCurrencyPerCreditWhole      = int64(1_000_000)
	maxCurrencyPerCreditMicros     = maxCurrencyPerCreditWhole * currencyRateScale

	MaxAssetSizeBytes          = 2 * 1024 * 1024 // 2 MiB
	maxImageDimensionPx        = 4096
	maxImagePixels             = 16 * 1024 * 1024 // 16 MP
	maxSettingsFieldLen        = 200
	maxOnlinePaymentURLLen     = 1000
	maxOnlinePaymentMessageLen = 500
	minCurrencyLen             = 2
	maxCurrencyLen             = 10
)

var (
	ErrInvalidAssetKind         = errors.New("asset kind must be logo, stamp, or qr")
	ErrAssetTooLarge            = errors.New("invoice asset exceeds maximum size of 2MB")
	ErrInvalidAssetFormat       = errors.New("invoice asset must be a valid PNG, JPEG, or WebP image")
	ErrInvalidSettings          = errors.New("invoice settings contain invalid characters or exceed length limits")
	ErrInvalidCurrency          = errors.New("currency must be 2 to 10 uppercase letters (e.g. HKD, USD)")
	ErrInvalidCurrencyPerCredit = errors.New("currency per credit must be a positive number up to 1,000,000 with at most 6 decimal places")
	ErrInvoiceTotalTooSmall     = errors.New("calculated invoice total must be at least 0.01")
	ErrInvoiceTotalTooLarge     = errors.New("calculated invoice total exceeds maximum allowed amount")
	ErrInvalidPaymentMethod     = errors.New("payment method must be bank or online")
	ErrInvalidPaymentURL        = errors.New("online payment URL must be a valid http or https URL")
	ErrTargetUserRequired       = errors.New("target user is required")
	ErrTargetUserNotFound       = errors.New("target user not found")
	ErrInvalidTargetUser        = errors.New("invoice target must be a normal user")
	ErrUserSelfIssueDisabled    = errors.New("self-issuing invoices is disabled; please contact an administrator")
)

type ProviderSettings struct {
	CompanyName          string `json:"companyName"`
	Currency             string `json:"currency"`
	CurrencyPerCredit    string `json:"currencyPerCredit"`
	AllowUserSelfIssue   bool   `json:"allowUserSelfIssue"`
	PaymentMethod        string `json:"paymentMethod"`
	BankName             string `json:"bankName"`
	BankCode             string `json:"bankCode"`
	BranchCode           string `json:"branchCode"`
	AccountNumber        string `json:"accountNumber"`
	AccountHolder        string `json:"accountHolder"`
	OnlinePaymentURL     string `json:"onlinePaymentUrl"`
	OnlinePaymentMessage string `json:"onlinePaymentMessage"`
	HasLogo              bool   `json:"hasLogo"`
	HasStamp             bool   `json:"hasStamp"`
	HasQR                bool   `json:"hasQr"`
}

type ActivePricing struct {
	Currency           string
	CurrencyPerCredit  string
	AllowUserSelfIssue bool
}

type storedProviderSettings struct {
	CompanyName          string `json:"companyName"`
	Currency             string `json:"currency,omitempty"`
	CurrencyPerCredit    string `json:"currencyPerCredit,omitempty"`
	AllowUserSelfIssue   bool   `json:"allowUserSelfIssue,omitempty"`
	PaymentMethod        string `json:"paymentMethod,omitempty"`
	BankName             string `json:"bankName"`
	BankCode             string `json:"bankCode"`
	BranchCode           string `json:"branchCode"`
	AccountNumber        string `json:"accountNumber"`
	AccountHolder        string `json:"accountHolder"`
	OnlinePaymentURL     string `json:"onlinePaymentUrl,omitempty"`
	OnlinePaymentMessage string `json:"onlinePaymentMessage,omitempty"`
}

type invoiceSnapshot struct {
	provider storedProviderSettings
	logo     *storedAsset
	stamp    *storedAsset
	qr       *storedAsset
}

type storedAsset struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type userBillingProfile struct {
	Username    string
	Role        string
	CompanyName string
	Address     string
	Attn        string
}

func (p storedProviderSettings) effectiveCurrency() string {
	if normalized, err := normalizeCurrency(p.Currency); err == nil {
		return normalized
	}
	return DefaultCurrency
}

func (p storedProviderSettings) effectiveCurrencyPerCredit() (string, int64) {
	if canonical, micros, err := parseCurrencyPerCredit(p.CurrencyPerCredit); err == nil {
		return canonical, micros
	}
	return DefaultCurrencyPerCredit, defaultCurrencyPerCreditMicros
}

func (p storedProviderSettings) effectivePaymentMethod() string {
	if normalized, err := normalizePaymentMethod(p.PaymentMethod); err == nil {
		return normalized
	}
	return PaymentMethodBank
}

func (p storedProviderSettings) isEmpty() bool {
	if p.effectivePaymentMethod() == PaymentMethodOnline {
		return false
	}
	rate, _ := p.effectiveCurrencyPerCredit()
	return p.CompanyName == "" &&
		p.BankName == "" &&
		p.BankCode == "" &&
		p.BranchCode == "" &&
		p.AccountNumber == "" &&
		p.AccountHolder == "" &&
		p.effectiveCurrency() == DefaultCurrency &&
		rate == DefaultCurrencyPerCredit
}

func parseCurrencyPerCredit(raw string) (string, int64, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return DefaultCurrencyPerCredit, defaultCurrencyPerCreditMicros, nil
	}

	parts := strings.Split(cleaned, ".")
	if len(parts) > 2 || parts[0] == "" || !allDigits(parts[0]) {
		return "", 0, ErrInvalidCurrencyPerCredit
	}

	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > maxCurrencyPerCreditWhole {
		return "", 0, ErrInvalidCurrencyPerCredit
	}

	fracMicros := int64(0)
	if len(parts) == 2 {
		if len(parts[1]) < 1 || len(parts[1]) > 6 || !allDigits(parts[1]) {
			return "", 0, ErrInvalidCurrencyPerCredit
		}
		padded := parts[1] + strings.Repeat("0", 6-len(parts[1]))
		fracMicros, err = strconv.ParseInt(padded, 10, 64)
		if err != nil {
			return "", 0, ErrInvalidCurrencyPerCredit
		}
	}

	micros := whole*currencyRateScale + fracMicros
	if micros <= 0 || micros > maxCurrencyPerCreditMicros {
		return "", 0, ErrInvalidCurrencyPerCredit
	}

	if fracMicros == 0 {
		return strconv.FormatInt(whole, 10), micros, nil
	}
	fracTrimmed := strings.TrimRight(fmt.Sprintf("%06d", fracMicros), "0")
	return fmt.Sprintf("%d.%s", whole, fracTrimmed), micros, nil
}

func formatCurrencyPerCreditDisplay(micros int64) string {
	whole := micros / currencyRateScale
	frac := fmt.Sprintf("%06d", micros%currencyRateScale)
	for len(frac) > 2 && frac[len(frac)-1] == '0' {
		frac = frac[:len(frac)-1]
	}
	return fmt.Sprintf("%s.%s", formatThousands(whole), frac)
}

func calculateInvoiceTotalCents(creditCents int64, rateMicros int64) (int64, error) {
	credits := creditCents / 100
	numerator := new(big.Int).Mul(big.NewInt(credits), big.NewInt(rateMicros))
	numerator.Add(numerator, big.NewInt(5000))
	totalCents := new(big.Int).Quo(numerator, big.NewInt(10000))
	if totalCents.Sign() <= 0 {
		return 0, ErrInvoiceTotalTooSmall
	}
	if totalCents.Cmp(big.NewInt(maxCreditAmountCents)) > 0 {
		return 0, ErrInvoiceTotalTooLarge
	}
	return totalCents.Int64(), nil
}

func normalizeCurrency(raw string) (string, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	if cleaned == "" {
		return DefaultCurrency, nil
	}
	if len(cleaned) < minCurrencyLen || len(cleaned) > maxCurrencyLen {
		return "", ErrInvalidCurrency
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] < 'A' || cleaned[i] > 'Z' {
			return "", ErrInvalidCurrency
		}
	}
	return cleaned, nil
}

func CurrencyPrefix(code string) string {
	normalized, err := normalizeCurrency(code)
	if err != nil {
		normalized = DefaultCurrency
	}
	switch normalized {
	case "HKD":
		return "HK$"
	case "USD":
		return "US$"
	case "CNY":
		return "CN¥"
	case "JPY":
		return "JP¥"
	case "SGD":
		return "S$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "TWD":
		return "NT$"
	case "AUD":
		return "A$"
	case "CAD":
		return "CA$"
	default:
		return normalized + " "
	}
}

func normalizePaymentMethod(raw string) (string, error) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	switch cleaned {
	case "", PaymentMethodBank:
		return PaymentMethodBank, nil
	case PaymentMethodOnline:
		return PaymentMethodOnline, nil
	default:
		return "", ErrInvalidPaymentMethod
	}
}

func validateOnlinePaymentURL(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", nil
	}
	if len([]rune(cleaned)) > maxOnlinePaymentURLLen {
		return "", ErrInvalidPaymentURL
	}
	for _, r := range cleaned {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrInvalidPaymentURL
		}
	}
	parsed, err := url.Parse(cleaned)
	if err != nil {
		return "", ErrInvalidPaymentURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.User != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return "", ErrInvalidPaymentURL
	}
	return cleaned, nil
}

func (u userBillingProfile) hasBillingFields() bool {
	return u.CompanyName != "" || u.Address != "" || u.Attn != ""
}

func ValidateAssetKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case AssetKindLogo:
		return AssetKindLogo, nil
	case AssetKindStamp:
		return AssetKindStamp, nil
	case AssetKindQR:
		return AssetKindQR, nil
	default:
		return "", ErrInvalidAssetKind
	}
}

func (s *Service) GetActivePricing(ctx context.Context) (ActivePricing, error) {
	defaults := ActivePricing{
		Currency:          DefaultCurrency,
		CurrencyPerCredit: DefaultCurrencyPerCredit,
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `
		SELECT value
		FROM settings
		WHERE category = ? AND key = ?`,
		invoiceSettingsCategory,
		providerSettingsKey,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return ActivePricing{}, fmt.Errorf("load invoice pricing: %w", err)
	}
	if strings.TrimSpace(raw) == "" {
		return defaults, nil
	}

	var stored storedProviderSettings
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return ActivePricing{}, fmt.Errorf("parse invoice provider settings: %w", err)
	}
	rate, _ := stored.effectiveCurrencyPerCredit()
	return ActivePricing{
		Currency:           stored.effectiveCurrency(),
		CurrencyPerCredit:  rate,
		AllowUserSelfIssue: stored.AllowUserSelfIssue,
	}, nil
}

func (s *Service) GetActiveCurrency(ctx context.Context) (string, error) {
	pricing, err := s.GetActivePricing(ctx)
	if err != nil {
		return "", err
	}
	return pricing.Currency, nil
}

func (s *Service) GetSettings(ctx context.Context) (*ProviderSettings, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, CASE WHEN key = ? THEN value ELSE '' END
		FROM settings
		WHERE category = ? AND key IN (?, ?, ?, ?) AND LENGTH(value) > 0`,
		providerSettingsKey,
		invoiceSettingsCategory,
		providerSettingsKey,
		logoAssetKey,
		stampAssetKey,
		qrAssetKey,
	)
	if err != nil {
		return nil, fmt.Errorf("load invoice settings: %w", err)
	}
	defer rows.Close()

	var stored storedProviderSettings
	var hasLogo, hasStamp, hasQR bool
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("scan invoice settings: %w", err)
		}
		switch key {
		case providerSettingsKey:
			if strings.TrimSpace(value) != "" {
				if err := json.Unmarshal([]byte(value), &stored); err != nil {
					return nil, fmt.Errorf("parse invoice provider settings: %w", err)
				}
			}
		case logoAssetKey:
			hasLogo = true
		case stampAssetKey:
			hasStamp = true
		case qrAssetKey:
			hasQR = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate invoice settings: %w", err)
	}

	rate, _ := stored.effectiveCurrencyPerCredit()
	return &ProviderSettings{
		CompanyName:          stored.CompanyName,
		Currency:             stored.effectiveCurrency(),
		CurrencyPerCredit:    rate,
		AllowUserSelfIssue:   stored.AllowUserSelfIssue,
		PaymentMethod:        stored.effectivePaymentMethod(),
		BankName:             stored.BankName,
		BankCode:             stored.BankCode,
		BranchCode:           stored.BranchCode,
		AccountNumber:        stored.AccountNumber,
		AccountHolder:        stored.AccountHolder,
		OnlinePaymentURL:     stored.OnlinePaymentURL,
		OnlinePaymentMessage: stored.OnlinePaymentMessage,
		HasLogo:              hasLogo,
		HasStamp:             hasStamp,
		HasQR:                hasQR,
	}, nil
}

func (s *Service) UpdateSettings(ctx context.Context, input ProviderSettings) (*ProviderSettings, error) {
	currency, err := normalizeCurrency(input.Currency)
	if err != nil {
		return nil, err
	}
	currencyPerCredit, _, err := parseCurrencyPerCredit(input.CurrencyPerCredit)
	if err != nil {
		return nil, err
	}
	paymentMethod, err := normalizePaymentMethod(input.PaymentMethod)
	if err != nil {
		return nil, err
	}
	onlinePaymentURL, err := validateOnlinePaymentURL(input.OnlinePaymentURL)
	if err != nil {
		return nil, err
	}

	cleaned := storedProviderSettings{
		CompanyName:          strings.TrimSpace(input.CompanyName),
		Currency:             currency,
		CurrencyPerCredit:    currencyPerCredit,
		AllowUserSelfIssue:   input.AllowUserSelfIssue,
		PaymentMethod:        paymentMethod,
		BankName:             strings.TrimSpace(input.BankName),
		BankCode:             strings.TrimSpace(input.BankCode),
		BranchCode:           strings.TrimSpace(input.BranchCode),
		AccountNumber:        strings.TrimSpace(input.AccountNumber),
		AccountHolder:        strings.TrimSpace(input.AccountHolder),
		OnlinePaymentURL:     onlinePaymentURL,
		OnlinePaymentMessage: strings.TrimSpace(input.OnlinePaymentMessage),
	}

	for _, field := range []string{
		cleaned.CompanyName,
		cleaned.BankName,
		cleaned.BankCode,
		cleaned.BranchCode,
		cleaned.AccountNumber,
		cleaned.AccountHolder,
	} {
		if strings.ContainsRune(field, '\x00') || len([]rune(field)) > maxSettingsFieldLen {
			return nil, ErrInvalidSettings
		}
	}
	if strings.ContainsRune(cleaned.OnlinePaymentMessage, '\x00') || len([]rune(cleaned.OnlinePaymentMessage)) > maxOnlinePaymentMessageLen {
		return nil, ErrInvalidSettings
	}

	payload, err := json.Marshal(cleaned)
	if err != nil {
		return nil, fmt.Errorf("marshal invoice settings: %w", err)
	}
	if err := s.upsertSetting(ctx, providerSettingsKey, string(payload)); err != nil {
		return nil, fmt.Errorf("save invoice settings: %w", err)
	}
	return s.GetSettings(ctx)
}

func (s *Service) UploadAsset(ctx context.Context, kind string, data []byte) (*ProviderSettings, error) {
	key, err := assetKeyForKind(kind)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrInvalidAssetFormat
	}
	if len(data) > MaxAssetSizeBytes {
		return nil, ErrAssetTooLarge
	}

	mimeType, err := validateImageBytes(data)
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(storedAsset{
		MimeType: mimeType,
		Data:     base64.StdEncoding.EncodeToString(data),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal invoice asset: %w", err)
	}
	if err := s.upsertSetting(ctx, key, string(payload)); err != nil {
		return nil, fmt.Errorf("save invoice asset: %w", err)
	}
	return s.GetSettings(ctx)
}

func (s *Service) DeleteAsset(ctx context.Context, kind string) (*ProviderSettings, error) {
	key, err := assetKeyForKind(kind)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM settings WHERE key = ? AND category = ?`,
		key, invoiceSettingsCategory,
	); err != nil {
		return nil, fmt.Errorf("delete invoice asset: %w", err)
	}
	return s.GetSettings(ctx)
}

// GetDBAsset returns only the admin-uploaded asset stored in the database (never filesystem fallback).
func (s *Service) GetDBAsset(ctx context.Context, kind string) ([]byte, string, bool, error) {
	key, err := assetKeyForKind(kind)
	if err != nil {
		return nil, "", false, err
	}
	if s.db == nil {
		return nil, "", false, nil
	}

	var raw string
	err = s.db.QueryRowContext(ctx,
		`SELECT value FROM settings WHERE key = ? AND category = ?`,
		key, invoiceSettingsCategory,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		log.Printf("⚠️ failed to load invoice DB asset %q: %v", key, err)
		return nil, "", false, fmt.Errorf("load invoice asset %q: %w", key, err)
	}

	var stored storedAsset
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		log.Printf("⚠️ failed to parse invoice DB asset %q: %v", key, err)
		return nil, "", false, fmt.Errorf("parse invoice asset %q: %w", key, err)
	}
	if !isAllowedImageMime(stored.MimeType) || strings.TrimSpace(stored.Data) == "" {
		return nil, "", false, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(stored.Data)
	if err != nil || len(decoded) == 0 {
		log.Printf("⚠️ failed to decode invoice DB asset %q: %v", key, err)
		return nil, "", false, nil
	}
	return decoded, stored.MimeType, true, nil
}

func (s *Service) upsertSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, category, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			category = excluded.category,
			updated_at = CURRENT_TIMESTAMP`,
		key, value, invoiceSettingsCategory,
	)
	return err
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// loadInvoiceSnapshot loads provider settings and branding/payment assets in a single SQL statement
// so PostgreSQL READ COMMITTED sees a consistent snapshot across settings + images.
func loadInvoiceSnapshot(ctx context.Context, q queryer) (invoiceSnapshot, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT key, value
		FROM settings
		WHERE category = ? AND key IN (?, ?, ?, ?)`,
		invoiceSettingsCategory,
		providerSettingsKey,
		logoAssetKey,
		stampAssetKey,
		qrAssetKey,
	)
	if err != nil {
		return invoiceSnapshot{}, fmt.Errorf("load invoice settings snapshot: %w", err)
	}
	defer rows.Close()

	var snapshot invoiceSnapshot
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return invoiceSnapshot{}, fmt.Errorf("scan invoice settings snapshot: %w", err)
		}
		switch key {
		case providerSettingsKey:
			if strings.TrimSpace(raw) != "" {
				if err := json.Unmarshal([]byte(raw), &snapshot.provider); err != nil {
					return invoiceSnapshot{}, fmt.Errorf("parse invoice provider settings: %w", err)
				}
			}
		case logoAssetKey:
			asset, err := parseStoredAsset(key, raw)
			if err != nil {
				return invoiceSnapshot{}, err
			}
			snapshot.logo = asset
		case stampAssetKey:
			asset, err := parseStoredAsset(key, raw)
			if err != nil {
				return invoiceSnapshot{}, err
			}
			snapshot.stamp = asset
		case qrAssetKey:
			asset, err := parseStoredAsset(key, raw)
			if err != nil {
				return invoiceSnapshot{}, err
			}
			snapshot.qr = asset
		}
	}
	if err := rows.Err(); err != nil {
		return invoiceSnapshot{}, fmt.Errorf("iterate invoice settings snapshot: %w", err)
	}
	return snapshot, nil
}

func parseStoredAsset(key, raw string) (*storedAsset, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var stored storedAsset
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil, fmt.Errorf("parse invoice asset %q: %w", key, err)
	}
	if strings.TrimSpace(stored.Data) == "" || !isAllowedImageMime(stored.MimeType) {
		return nil, nil
	}
	return &stored, nil
}

func loadUserBillingFromQueryer(ctx context.Context, q queryer, userID string) (userBillingProfile, error) {
	var profile userBillingProfile
	err := q.QueryRowContext(ctx, `
		SELECT COALESCE(u.username, ''),
			COALESCE(u.role, ''),
			COALESCE(bp.company_name, ''),
			COALESCE(bp.address, ''),
			COALESCE(bp.attn, '')
		FROM users u
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE u.id = ?`, userID,
	).Scan(&profile.Username, &profile.Role, &profile.CompanyName, &profile.Address, &profile.Attn)
	if errors.Is(err, sql.ErrNoRows) {
		return userBillingProfile{}, ErrTargetUserNotFound
	}
	if err != nil {
		return userBillingProfile{}, fmt.Errorf("load user billing profile: %w", err)
	}
	return profile, nil
}

func assetKeyForKind(kind string) (string, error) {
	validated, err := ValidateAssetKind(kind)
	if err != nil {
		return "", err
	}
	switch validated {
	case AssetKindLogo:
		return logoAssetKey, nil
	case AssetKindStamp:
		return stampAssetKey, nil
	case AssetKindQR:
		return qrAssetKey, nil
	default:
		return "", ErrInvalidAssetKind
	}
}

func isAllowedImageMime(mimeType string) bool {
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}

func validateImageBytes(data []byte) (string, error) {
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err == nil {
		if err := validateImageDimensions(cfg); err != nil {
			return "", err
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			return "", ErrInvalidAssetFormat
		}
		return "image/png", nil
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil {
		if err := validateImageDimensions(cfg); err != nil {
			return "", err
		}
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			return "", ErrInvalidAssetFormat
		}
		return "image/jpeg", nil
	}
	if cfg, ok := parseWebPConfig(data); ok {
		if err := validateImageDimensions(cfg); err != nil {
			return "", err
		}
		return "image/webp", nil
	}
	return "", ErrInvalidAssetFormat
}

func validateImageDimensions(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageDimensionPx || cfg.Height > maxImageDimensionPx {
		return ErrInvalidAssetFormat
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return ErrInvalidAssetFormat
	}
	return nil
}

// parseWebPConfig validates the RIFF/WEBP container size, chunk framing, and VP8 / VP8L / VP8X bitstream header dimensions.
func parseWebPConfig(data []byte) (image.Config, bool) {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return image.Config{}, false
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	expectedLen := uint64(riffSize) + 8
	if riffSize < 12 || (expectedLen != uint64(len(data)) && (riffSize%2 == 0 || expectedLen+1 != uint64(len(data)))) {
		return image.Config{}, false
	}

	chunkFourCC := string(data[12:16])
	chunkSize := binary.LittleEndian.Uint32(data[16:20])
	if uint64(chunkSize)+12 > uint64(riffSize) || uint64(chunkSize)+20 > uint64(len(data)) {
		return image.Config{}, false
	}
	payload := data[20 : 20+chunkSize]

	switch chunkFourCC {
	case "VP8 ":
		// Lossy VP8 keyframe header: bit 0 of frame tag must be 0 (keyframe) + start code (0x9d 0x01 0x2a) + width/height.
		if len(payload) < 10 || payload[0]&1 != 0 || payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a {
			return image.Config{}, false
		}
		width := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3fff)
		height := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3fff)
		return image.Config{Width: width, Height: height}, true
	case "VP8L":
		// Lossless VP8L header: signature byte 0x2f + 4-byte packed width/height (14 bits each, minus 1) + 3-bit version (must be 0).
		if len(payload) < 5 || payload[0] != 0x2f {
			return image.Config{}, false
		}
		bits := binary.LittleEndian.Uint32(payload[1:5])
		if bits>>29 != 0 {
			return image.Config{}, false
		}
		width := int(bits&0x3fff) + 1
		height := int((bits>>14)&0x3fff) + 1
		return image.Config{Width: width, Height: height}, true
	case "VP8X":
		// RFC 9649 §2.7: VP8X chunk must be 10 bytes, reserved flag bits 0, and followed by at least one image chunk (VP8 /VP8L/ANIM).
		if chunkSize != 10 || payload[0]&0xc1 != 0 || payload[1] != 0 || payload[2] != 0 || payload[3] != 0 {
			return image.Config{}, false
		}
		width := int(uint32(payload[4])|uint32(payload[5])<<8|uint32(payload[6])<<16) + 1
		height := int(uint32(payload[7])|uint32(payload[8])<<8|uint32(payload[9])<<16) + 1

		offset := uint64(20) + uint64(chunkSize) + uint64(chunkSize%2)
		hasImageChunk := false
		for offset < expectedLen {
			if offset+8 > expectedLen || offset+8 > uint64(len(data)) {
				return image.Config{}, false
			}
			subFourCC := string(data[offset : offset+4])
			subSize := uint64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
			next := offset + 8 + subSize + (subSize % 2)
			if offset+8+subSize > expectedLen || next > uint64(len(data)) {
				return image.Config{}, false
			}
			if subFourCC == "VP8 " || subFourCC == "VP8L" || subFourCC == "ANIM" {
				hasImageChunk = true
			}
			offset = next
		}
		if !hasImageChunk {
			return image.Config{}, false
		}
		return image.Config{Width: width, Height: height}, true
	default:
		return image.Config{}, false
	}
}

func buildRenderData(
	invoiceNumber string,
	invoiceDate string,
	creditQuantity string,
	creditAmount string,
	snapshot invoiceSnapshot,
	billing userBillingProfile,
	dbConfigured bool,
) renderData {
	provider := snapshot.provider
	currency := provider.effectiveCurrency()
	currencyPrefix := CurrencyPrefix(currency)
	rateCanonical, rateMicros := provider.effectiveCurrencyPerCredit()
	paymentMethod := provider.effectivePaymentMethod()

	providerName := provider.CompanyName
	providerTermName := providerName
	if providerName == "" {
		if !dbConfigured {
			providerName = "[Your company name]"
		}
		providerTermName = "the service provider"
	}

	var bankName, bankCode, branchCode, accountNumber, accountHolder string
	var hasBankDetails bool
	var onlinePaymentURL string
	var onlinePaymentMessageLines []string
	var qrSrcAttr template.HTMLAttr
	var hasOnlinePayment bool

	if paymentMethod == PaymentMethodOnline {
		if validURL, err := validateOnlinePaymentURL(provider.OnlinePaymentURL); err == nil {
			onlinePaymentURL = validURL
		}
		onlinePaymentMessageLines = splitNonEmptyLines(provider.OnlinePaymentMessage)
		qrSrcAttr = buildImageSrcAttr(snapshot.qr)
		hasOnlinePayment = onlinePaymentURL != "" || qrSrcAttr != "" || len(onlinePaymentMessageLines) > 0
	} else {
		bankName = provider.BankName
		bankCode = provider.BankCode
		branchCode = provider.BranchCode
		accountNumber = provider.AccountNumber
		accountHolder = provider.AccountHolder
		if accountHolder == "" && provider.CompanyName != "" && (bankName != "" || bankCode != "" || branchCode != "" || accountNumber != "") {
			accountHolder = provider.CompanyName
		}

		if !dbConfigured {
			if bankName == "" {
				bankName = "[Bank name]"
			}
			if bankCode == "" {
				bankCode = "[Bank code]"
			}
			if branchCode == "" {
				branchCode = "[Branch code]"
			}
			if accountNumber == "" {
				accountNumber = "[Account number]"
			}
			if accountHolder == "" {
				accountHolder = "[Account holder name]"
			}
		}

		hasBankDetails = bankName != "" || bankCode != "" || branchCode != "" || accountNumber != "" || accountHolder != ""
	}

	customerName := billing.CompanyName
	customerTermName := customerName
	if customerName == "" {
		if dbConfigured && billing.Username != "" {
			customerName = billing.Username
			customerTermName = "the client"
		} else {
			customerName = "[Client legal name]"
			customerTermName = "the client"
		}
	}

	addressLines := splitNonEmptyLines(billing.Address)
	if len(addressLines) == 0 && !dbConfigured {
		addressLines = []string{"[Client billing address]"}
	}

	customerAttn := billing.Attn
	if customerAttn == "" && !dbConfigured {
		customerAttn = "[Contact name]"
	}

	return renderData{
		InvoiceNumber:             invoiceNumber,
		InvoiceDate:               invoiceDate,
		CreditQuantity:            creditQuantity,
		CreditAmount:              creditAmount,
		Currency:                  currency,
		CurrencyPrefix:            currencyPrefix,
		CurrencyPerCredit:         rateCanonical,
		CurrencyPerCreditDisplay:  formatCurrencyPerCreditDisplay(rateMicros),
		ShowConversionRate:        rateMicros != defaultCurrencyPerCreditMicros,
		ProviderName:              providerName,
		PaymentMethod:             paymentMethod,
		BankName:                  bankName,
		BankCode:                  bankCode,
		BranchCode:                branchCode,
		AccountNumber:             accountNumber,
		AccountHolder:             accountHolder,
		HasBankDetails:            hasBankDetails,
		OnlinePaymentURL:          onlinePaymentURL,
		OnlinePaymentMessageLines: onlinePaymentMessageLines,
		QRSrcAttr:                 qrSrcAttr,
		HasOnlinePayment:          hasOnlinePayment,
		CustomerName:              customerName,
		CustomerAddressLines:      addressLines,
		CustomerAttn:              customerAttn,
		ProviderTermName:          providerTermName,
		CustomerTermName:          customerTermName,
		LogoSrcAttr:               buildImageSrcAttr(snapshot.logo),
		StampSrcAttr:              buildImageSrcAttr(snapshot.stamp),
	}
}

func splitNonEmptyLines(raw string) []string {
	if raw == "" {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func buildImageSrcAttr(asset *storedAsset) template.HTMLAttr {
	if asset == nil || asset.Data == "" || !isAllowedImageMime(asset.MimeType) {
		return ""
	}
	for i := 0; i < len(asset.Data); i++ {
		c := asset.Data[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=') {
			return ""
		}
	}
	return template.HTMLAttr(`src="data:` + asset.MimeType + `;base64,` + asset.Data + `"`)
}

var _ queryer = (*database.Tx)(nil)
