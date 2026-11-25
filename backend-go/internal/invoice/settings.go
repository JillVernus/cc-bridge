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
	"strings"

	"github.com/JillVernus/cc-bridge/internal/database"
)

const (
	invoiceSettingsCategory = "invoice"
	providerSettingsKey     = "invoice_provider_settings"
	logoAssetKey            = "invoice_asset_logo"
	stampAssetKey           = "invoice_asset_stamp"

	AssetKindLogo  = "logo"
	AssetKindStamp = "stamp"

	MaxAssetSizeBytes   = 2 * 1024 * 1024 // 2 MiB
	maxImageDimensionPx = 4096
	maxImagePixels      = 16 * 1024 * 1024 // 16 MP
	maxSettingsFieldLen = 200
)

var (
	ErrInvalidAssetKind   = errors.New("asset kind must be logo or stamp")
	ErrAssetTooLarge      = errors.New("invoice asset exceeds maximum size of 2MB")
	ErrInvalidAssetFormat = errors.New("invoice asset must be a valid PNG, JPEG, or WebP image")
	ErrInvalidSettings    = errors.New("invoice settings contain invalid characters or exceed length limits")
)

type ProviderSettings struct {
	CompanyName   string `json:"companyName"`
	BankName      string `json:"bankName"`
	BankCode      string `json:"bankCode"`
	BranchCode    string `json:"branchCode"`
	AccountNumber string `json:"accountNumber"`
	AccountHolder string `json:"accountHolder"`
	HasLogo       bool   `json:"hasLogo"`
	HasStamp      bool   `json:"hasStamp"`
}

type storedProviderSettings struct {
	CompanyName   string `json:"companyName"`
	BankName      string `json:"bankName"`
	BankCode      string `json:"bankCode"`
	BranchCode    string `json:"branchCode"`
	AccountNumber string `json:"accountNumber"`
	AccountHolder string `json:"accountHolder"`
}

type storedAsset struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type userBillingProfile struct {
	Username    string
	CompanyName string
	Address     string
	Attn        string
}

func (p storedProviderSettings) isEmpty() bool {
	return p.CompanyName == "" &&
		p.BankName == "" &&
		p.BankCode == "" &&
		p.BranchCode == "" &&
		p.AccountNumber == "" &&
		p.AccountHolder == ""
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
	default:
		return "", ErrInvalidAssetKind
	}
}

func (s *Service) GetSettings(ctx context.Context) (*ProviderSettings, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, CASE WHEN key = ? THEN value ELSE '' END
		FROM settings
		WHERE category = ? AND key IN (?, ?, ?) AND LENGTH(value) > 0`,
		providerSettingsKey,
		invoiceSettingsCategory,
		providerSettingsKey,
		logoAssetKey,
		stampAssetKey,
	)
	if err != nil {
		return nil, fmt.Errorf("load invoice settings: %w", err)
	}
	defer rows.Close()

	var stored storedProviderSettings
	var hasLogo, hasStamp bool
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
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate invoice settings: %w", err)
	}

	return &ProviderSettings{
		CompanyName:   stored.CompanyName,
		BankName:      stored.BankName,
		BankCode:      stored.BankCode,
		BranchCode:    stored.BranchCode,
		AccountNumber: stored.AccountNumber,
		AccountHolder: stored.AccountHolder,
		HasLogo:       hasLogo,
		HasStamp:      hasStamp,
	}, nil
}

func (s *Service) UpdateSettings(ctx context.Context, input ProviderSettings) (*ProviderSettings, error) {
	cleaned := storedProviderSettings{
		CompanyName:   strings.TrimSpace(input.CompanyName),
		BankName:      strings.TrimSpace(input.BankName),
		BankCode:      strings.TrimSpace(input.BankCode),
		BranchCode:    strings.TrimSpace(input.BranchCode),
		AccountNumber: strings.TrimSpace(input.AccountNumber),
		AccountHolder: strings.TrimSpace(input.AccountHolder),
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

// loadInvoiceSnapshot loads provider settings and both branding assets in a single SQL statement
// so PostgreSQL READ COMMITTED sees a consistent snapshot across settings + images.
func loadInvoiceSnapshot(ctx context.Context, q queryer) (storedProviderSettings, *storedAsset, *storedAsset, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT key, value
		FROM settings
		WHERE category = ? AND key IN (?, ?, ?)`,
		invoiceSettingsCategory,
		providerSettingsKey,
		logoAssetKey,
		stampAssetKey,
	)
	if err != nil {
		return storedProviderSettings{}, nil, nil, fmt.Errorf("load invoice settings snapshot: %w", err)
	}
	defer rows.Close()

	var provider storedProviderSettings
	var logoAsset, stampAsset *storedAsset
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return storedProviderSettings{}, nil, nil, fmt.Errorf("scan invoice settings snapshot: %w", err)
		}
		switch key {
		case providerSettingsKey:
			if strings.TrimSpace(raw) != "" {
				if err := json.Unmarshal([]byte(raw), &provider); err != nil {
					return storedProviderSettings{}, nil, nil, fmt.Errorf("parse invoice provider settings: %w", err)
				}
			}
		case logoAssetKey:
			asset, err := parseStoredAsset(key, raw)
			if err != nil {
				return storedProviderSettings{}, nil, nil, err
			}
			logoAsset = asset
		case stampAssetKey:
			asset, err := parseStoredAsset(key, raw)
			if err != nil {
				return storedProviderSettings{}, nil, nil, err
			}
			stampAsset = asset
		}
	}
	if err := rows.Err(); err != nil {
		return storedProviderSettings{}, nil, nil, fmt.Errorf("iterate invoice settings snapshot: %w", err)
	}
	return provider, logoAsset, stampAsset, nil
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
			COALESCE(bp.company_name, ''),
			COALESCE(bp.address, ''),
			COALESCE(bp.attn, '')
		FROM users u
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE u.id = ?`, userID,
	).Scan(&profile.Username, &profile.CompanyName, &profile.Address, &profile.Attn)
	if errors.Is(err, sql.ErrNoRows) {
		return userBillingProfile{}, nil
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
	if validated == AssetKindLogo {
		return logoAssetKey, nil
	}
	return stampAssetKey, nil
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
	provider storedProviderSettings,
	logoAsset *storedAsset,
	stampAsset *storedAsset,
	billing userBillingProfile,
	dbConfigured bool,
) renderData {
	providerName := provider.CompanyName
	providerTermName := providerName
	if providerName == "" {
		if !dbConfigured {
			providerName = "[Your company name]"
		}
		providerTermName = "the service provider"
	}

	bankName := provider.BankName
	bankCode := provider.BankCode
	branchCode := provider.BranchCode
	accountNumber := provider.AccountNumber
	accountHolder := provider.AccountHolder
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

	hasBankDetails := bankName != "" || bankCode != "" || branchCode != "" || accountNumber != "" || accountHolder != ""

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

	var addressLines []string
	if billing.Address != "" {
		for _, line := range strings.Split(strings.ReplaceAll(billing.Address, "\r\n", "\n"), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				addressLines = append(addressLines, trimmed)
			}
		}
	} else if !dbConfigured {
		addressLines = []string{"[Client billing address]"}
	}

	customerAttn := billing.Attn
	if customerAttn == "" && !dbConfigured {
		customerAttn = "[Contact name]"
	}

	return renderData{
		InvoiceNumber:        invoiceNumber,
		InvoiceDate:          invoiceDate,
		CreditQuantity:       creditQuantity,
		CreditAmount:         creditAmount,
		ProviderName:         providerName,
		BankName:             bankName,
		BankCode:             bankCode,
		BranchCode:           branchCode,
		AccountNumber:        accountNumber,
		AccountHolder:        accountHolder,
		HasBankDetails:       hasBankDetails,
		CustomerName:         customerName,
		CustomerAddressLines: addressLines,
		CustomerAttn:         customerAttn,
		ProviderTermName:     providerTermName,
		CustomerTermName:     customerTermName,
		LogoSrcAttr:          buildImageSrcAttr(logoAsset),
		StampSrcAttr:         buildImageSrcAttr(stampAsset),
	}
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
