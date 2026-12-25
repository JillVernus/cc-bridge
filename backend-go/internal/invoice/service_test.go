package invoice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/webauth"
)

func TestPackagedDemoInvoiceTemplateAndAssets(t *testing.T) {
	dbService, userID := newInvoiceServiceForTest(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for source, destination := range map[string]string{
		"template.html":    "invoice-template.html",
		"assets/logo.png":  "assets/image2.png",
		"assets/stamp.png": "assets/image1.png",
	} {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, destination), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service, err := NewServiceWithTemplateDir(dbService.db, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"logo.png", "stamp.png"} {
		data, ok := service.Asset(name)
		if !ok {
			t.Fatalf("missing demo asset %s", name)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Fatalf("invalid demo PNG %s: %v", name, err)
		}
	}
	issued, err := service.Issue(context.Background(), userID, "1000")
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := service.GetHTML(context.Background(), issued.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"CC-Bridge Demo Company", "Example Customer", "DEMO-ACCOUNT-NOT-PAYABLE", "Not valid for payment.", "HK$1,000.00"} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("demo invoice missing %q", expected)
		}
	}
	if strings.Contains(rendered, "One credit is equivalent to") {
		t.Errorf("demo invoice should not contain legacy credit-to-HKD equivalence line")
	}
}

func TestServiceLoadsPrivateTemplateAndAssetsFromIgnoredDirectory(t *testing.T) {
	dbService, _ := newInvoiceServiceForTest(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatalf("create assets directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "invoice-template.html"), []byte(`Invoice {{.InvoiceNumber}} {{.InvoiceDate}} {{.CreditQuantity}} {{.CreditAmount}}`), 0o600); err != nil {
		t.Fatalf("write private template: %v", err)
	}
	for _, name := range []string{"image1.png", "image2.png"} {
		if err := os.WriteFile(filepath.Join(dir, "assets", name), []byte(name), 0o600); err != nil {
			t.Fatalf("write private asset: %v", err)
		}
	}

	service, err := NewServiceWithTemplateDir(dbService.db, dir)
	if err != nil {
		t.Fatalf("load private template: %v", err)
	}
	if logo, ok := service.Asset("logo.png"); !ok || string(logo) != "image2.png" {
		t.Fatalf("private logo = %q, ok=%v", logo, ok)
	}
	if stamp, ok := service.Asset("stamp.png"); !ok || string(stamp) != "image1.png" {
		t.Fatalf("private stamp = %q, ok=%v", stamp, ok)
	}
}

func TestServiceIssuesNumberedImmutableInvoices(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	service.now = func() time.Time {
		return time.Date(2026, time.August, 10, 2, 30, 0, 0, time.UTC)
	}

	first, err := service.Issue(context.Background(), userID, "1000")
	if err != nil {
		t.Fatalf("issue first invoice: %v", err)
	}
	second, err := service.Issue(context.Background(), userID, "2500")
	if err != nil {
		t.Fatalf("issue second invoice: %v", err)
	}

	if first.InvoiceNumber != "I2026081001" || second.InvoiceNumber != "I2026081002" {
		t.Fatalf("invoice numbers = %q, %q", first.InvoiceNumber, second.InvoiceNumber)
	}
	if first.CreditQuantity != "1,000" || second.CreditQuantity != "2,500" {
		t.Fatalf("credit quantities = %q, %q", first.CreditQuantity, second.CreditQuantity)
	}
	if first.CreditAmount != "1,000.00" || second.CreditAmount != "2,500.00" {
		t.Fatalf("credit amounts = %q, %q", first.CreditAmount, second.CreditAmount)
	}
	if first.CurrencyPerCredit != DefaultCurrencyPerCredit || second.CurrencyPerCredit != DefaultCurrencyPerCredit {
		t.Fatalf("currency rates = %q, %q", first.CurrencyPerCredit, second.CurrencyPerCredit)
	}

	rendered, err := service.GetHTML(context.Background(), first.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("get invoice HTML: %v", err)
	}
	for _, expected := range []string{
		"I2026081001",
		"10 Aug 2026",
		"HK$1,000.00",
		"Print / Save as PDF",
		`class="table-currency">Currency: HKD`,
		"<td>1,000</td>",
		"border-bottom: 1px dotted var(--muted)",
		"border: 1px solid var(--navy)",
		".signature::before",
		"This invoice is computer-generated and no signature is required.",
	} {
		if !strings.Contains(rendered, expected) {
			t.Fatalf("rendered invoice missing %q", expected)
		}
	}
	if strings.Contains(rendered, "{{.InvoiceNumber}}") || strings.Contains(rendered, "{{.CreditQuantity}}") || strings.Contains(rendered, "{{.CreditAmount}}") {
		t.Fatal("rendered invoice still contains template variables")
	}
	if strings.Contains(rendered, "Rate: 1 credit =") {
		t.Fatal("1:1 invoice should not render conversion rate note")
	}

	items, err := service.List(context.Background(), userID, false)
	if err != nil {
		t.Fatalf("list invoices: %v", err)
	}
	if len(items) != 2 || items[0].InvoiceNumber != second.InvoiceNumber {
		t.Fatalf("invoice list = %+v", items)
	}
	if _, err := service.GetHTML(context.Background(), first.InvoiceNumber, "another-user", false); !errors.Is(err, ErrInvoiceNotFound) {
		t.Fatalf("other user GetHTML error = %v, want ErrInvoiceNotFound", err)
	}
}

func TestServiceResetsSequenceOnHongKongBusinessDate(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	service.now = func() time.Time {
		return time.Date(2026, time.August, 10, 15, 59, 0, 0, time.UTC)
	}
	first, err := service.Issue(context.Background(), userID, "1")
	if err != nil {
		t.Fatalf("issue before Hong Kong midnight: %v", err)
	}

	service.now = func() time.Time {
		return time.Date(2026, time.August, 10, 16, 1, 0, 0, time.UTC)
	}
	second, err := service.Issue(context.Background(), userID, "1")
	if err != nil {
		t.Fatalf("issue after Hong Kong midnight: %v", err)
	}
	if first.InvoiceNumber != "I2026081001" || second.InvoiceNumber != "I2026081101" {
		t.Fatalf("invoice numbers = %q, %q", first.InvoiceNumber, second.InvoiceNumber)
	}
}

func TestParseCreditAmountRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "1.234", "1.", ".5", "1,000", "abc"} {
		t.Run(value, func(t *testing.T) {
			if _, err := parseCreditAmount(value); !errors.Is(err, ErrInvalidAmount) {
				t.Fatalf("parseCreditAmount(%q) error = %v", value, err)
			}
		})
	}
}

func TestDBSettingsAndUserBillingOverrideDirectoryTemplateAndStayImmutable(t *testing.T) {
	baseService, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()

	// Seed a directory demo template to prove DB settings take precedence even when INVOICE_TEMPLATE_DIR is set.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "invoice-template.html"), []byte("STATIC DEMO TEMPLATE {{.InvoiceNumber}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image1.png", "image2.png"} {
		if err := os.WriteFile(filepath.Join(dir, "assets", name), makeTestPNG(t, color.RGBA{R: 10, G: 20, B: 30, A: 255}), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service, err := NewServiceWithTemplateDir(baseService.db, dir)
	if err != nil {
		t.Fatalf("NewServiceWithTemplateDir: %v", err)
	}

	// Update provider settings & upload both images into DB.
	updated, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:   "Acme Cloud Services Ltd",
		BankName:      "Test Bank HK",
		BankCode:      "016",
		BranchCode:    "478",
		AccountNumber: "1234-5678-9",
		AccountHolder: "Acme Cloud Services Ltd",
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if updated.CompanyName != "Acme Cloud Services Ltd" || updated.HasLogo || updated.HasStamp {
		t.Fatalf("unexpected settings after text update: %+v", updated)
	}

	logoV1 := makeTestPNG(t, color.RGBA{R: 200, G: 10, B: 10, A: 255})
	stampV1 := makeTestPNG(t, color.RGBA{R: 10, G: 10, B: 200, A: 255})
	if updated, err = service.UploadAsset(ctx, AssetKindLogo, logoV1); err != nil || !updated.HasLogo {
		t.Fatalf("UploadAsset(logo): settings=%+v, err=%v", updated, err)
	}
	if updated, err = service.UploadAsset(ctx, AssetKindStamp, stampV1); err != nil || !updated.HasStamp {
		t.Fatalf("UploadAsset(stamp): settings=%+v, err=%v", updated, err)
	}

	// Configure portal user's customer billing profile via webauth.
	authSvc := webauth.NewService(webauth.NewStore(baseService.db))
	if err := authSvc.SetBillingProfile(ctx, userID, "Beta <Client> Ltd", "Unit 1, Floor 2\nHong Kong", "Alice & Bob"); err != nil {
		t.Fatalf("SetBillingProfile: %v", err)
	}

	issued, err := service.Issue(ctx, userID, "2000")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	// Mutate settings and logo after issuing to verify the issued invoice snapshot is immutable.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{CompanyName: "Changed Provider Name"}); err != nil {
		t.Fatalf("second UpdateSettings: %v", err)
	}
	logoV2 := makeTestPNG(t, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	if _, err := service.UploadAsset(ctx, AssetKindLogo, logoV2); err != nil {
		t.Fatalf("second UploadAsset: %v", err)
	}

	rendered, err := service.GetHTML(ctx, issued.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML: %v", err)
	}
	if strings.Contains(rendered, "STATIC DEMO TEMPLATE") {
		t.Fatal("rendered invoice unexpectedly used directory template instead of DB settings")
	}
	if strings.Contains(rendered, "Changed Provider Name") {
		t.Fatal("rendered invoice mutated after provider update")
	}

	wantLogoDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logoV1)
	wantStampDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(stampV1)
	for _, expected := range []string{
		"Acme Cloud Services Ltd",
		"Test Bank HK",
		"1234-5678-9",
		"Beta &lt;Client&gt; Ltd",
		"Unit 1, Floor 2<br />Hong Kong",
		"Alice &amp; Bob",
		"If Acme Cloud Services Ltd terminates the service",
		"If Beta &lt;Client&gt; Ltd terminates the service",
		wantLogoDataURL,
		wantStampDataURL,
		"HK$2,000.00",
	} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("rendered invoice missing %q", expected)
		}
	}

	// Verify DeleteAsset removes image from DB settings.
	afterDelete, err := service.DeleteAsset(ctx, AssetKindStamp)
	if err != nil {
		t.Fatalf("DeleteAsset(stamp): %v", err)
	}
	if afterDelete.HasStamp {
		t.Fatal("expected HasStamp=false after delete")
	}
}

func TestUploadAssetValidation(t *testing.T) {
	service, _ := newInvoiceServiceForTest(t)
	ctx := context.Background()

	if _, err := service.UploadAsset(ctx, "banner", makeTestPNG(t, color.Black)); !errors.Is(err, ErrInvalidAssetKind) {
		t.Fatalf("invalid kind error = %v, want ErrInvalidAssetKind", err)
	}
	if _, err := service.UploadAsset(ctx, AssetKindLogo, []byte{}); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("empty asset error = %v, want ErrInvalidAssetFormat", err)
	}
	if _, err := service.UploadAsset(ctx, AssetKindLogo, []byte("not-an-image")); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("invalid format error = %v, want ErrInvalidAssetFormat", err)
	}
	if _, err := service.UploadAsset(ctx, AssetKindLogo, []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("svg asset error = %v, want ErrInvalidAssetFormat", err)
	}
	// Spoofed 12-byte WebP stub, VP8X without image chunk, and trailing garbage must be rejected.
	if _, err := service.UploadAsset(ctx, AssetKindLogo, []byte("RIFF\x00\x00\x00\x00WEBP")); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("spoofed webp stub error = %v, want ErrInvalidAssetFormat", err)
	}
	spoofedVP8X := make([]byte, 30)
	copy(spoofedVP8X[0:4], "RIFF")
	binary.LittleEndian.PutUint32(spoofedVP8X[4:8], 22)
	copy(spoofedVP8X[8:12], "WEBP")
	copy(spoofedVP8X[12:16], "VP8X")
	binary.LittleEndian.PutUint32(spoofedVP8X[16:20], 10)
	if _, err := service.UploadAsset(ctx, AssetKindLogo, spoofedVP8X); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("vp8x without image chunk error = %v, want ErrInvalidAssetFormat", err)
	}
	trailingWebP := append(makeTestWebPVP8L(), []byte("trailing-garbage")...)
	if _, err := service.UploadAsset(ctx, AssetKindLogo, trailingWebP); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("webp with trailing bytes error = %v, want ErrInvalidAssetFormat", err)
	}
	// Truncated PNG (valid header, corrupt body) must be rejected by full decode.
	validPNG := makeTestPNG(t, color.Black)
	if _, err := service.UploadAsset(ctx, AssetKindLogo, validPNG[:len(validPNG)/2]); !errors.Is(err, ErrInvalidAssetFormat) {
		t.Fatalf("truncated png error = %v, want ErrInvalidAssetFormat", err)
	}
	if _, err := service.UploadAsset(ctx, AssetKindLogo, make([]byte, MaxAssetSizeBytes+1)); !errors.Is(err, ErrAssetTooLarge) {
		t.Fatalf("oversized asset error = %v, want ErrAssetTooLarge", err)
	}

	// Valid JPEG and valid VP8L WebP should succeed.
	if settings, err := service.UploadAsset(ctx, AssetKindLogo, makeTestJPEG(t)); err != nil || !settings.HasLogo {
		t.Fatalf("valid JPEG upload failed: settings=%+v err=%v", settings, err)
	}
	if _, mimeType, ok, err := service.GetDBAsset(ctx, AssetKindLogo); err != nil || !ok || mimeType != "image/jpeg" {
		t.Fatalf("GetDBAsset JPEG = ok=%v mime=%q err=%v", ok, mimeType, err)
	}
	if settings, err := service.UploadAsset(ctx, AssetKindStamp, makeTestWebPVP8L()); err != nil || !settings.HasStamp {
		t.Fatalf("valid WebP upload failed: settings=%+v err=%v", settings, err)
	}
	if _, mimeType, ok, err := service.GetDBAsset(ctx, AssetKindStamp); err != nil || !ok || mimeType != "image/webp" {
		t.Fatalf("GetDBAsset WebP = ok=%v mime=%q err=%v", ok, mimeType, err)
	}
}

func TestPartialDBConfigOmitsUnsetBankRowsAndPreservesCustomTemplateUntilProviderConfigured(t *testing.T) {
	baseService, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "invoice-template.html"), []byte("CUSTOM DIR {{.InvoiceNumber}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image1.png", "image2.png"} {
		if err := os.WriteFile(filepath.Join(dir, "assets", name), makeTestPNG(t, color.Black), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service, err := NewServiceWithTemplateDir(baseService.db, dir)
	if err != nil {
		t.Fatalf("NewServiceWithTemplateDir: %v", err)
	}

	// Setting only a user billing profile or uploading a QR while still in bank mode does NOT override a custom INVOICE_TEMPLATE_DIR.
	authSvc := webauth.NewService(webauth.NewStore(baseService.db))
	if err := authSvc.SetBillingProfile(ctx, userID, "Only Customer Co", "", ""); err != nil {
		t.Fatalf("SetBillingProfile: %v", err)
	}
	if _, err := service.UploadAsset(ctx, AssetKindQR, makeTestPNG(t, color.Black)); err != nil {
		t.Fatalf("UploadAsset(qr): %v", err)
	}
	first, err := service.Issue(ctx, userID, "100")
	if err != nil {
		t.Fatalf("Issue before provider config: %v", err)
	}
	firstHTML, err := service.GetHTML(ctx, first.InvoiceNumber, userID, false)
	if err != nil || !strings.Contains(firstHTML, "CUSTOM DIR "+first.InvoiceNumber) {
		t.Fatalf("expected custom dir template to remain active before provider config, got: %s", firstHTML)
	}

	// Configure partial provider settings (no bank code, no branch code, blank account holder -> defaults to companyName).
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:   "Minimal Provider Ltd",
		BankName:      "FPS Only Bank",
		AccountNumber: "FPS-12345",
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	second, err := service.Issue(ctx, userID, "200")
	if err != nil {
		t.Fatalf("Issue with partial provider config: %v", err)
	}
	secondHTML, err := service.GetHTML(ctx, second.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML: %v", err)
	}
	for _, forbidden := range []string{"[Bank code]", "[Branch code]", "[Your company name]", "[Contact name]", "[Client billing address]"} {
		if strings.Contains(secondHTML, forbidden) {
			t.Errorf("partial DB invoice should not contain placeholder %q", forbidden)
		}
	}
	for _, required := range []string{"Minimal Provider Ltd", "FPS Only Bank", "FPS-12345", "Only Customer Co"} {
		if !strings.Contains(secondHTML, required) {
			t.Errorf("partial DB invoice missing %q", required)
		}
	}

	// NUL byte and overly long settings must be rejected.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{CompanyName: "Bad\x00Name"}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("nul byte settings error = %v, want ErrInvalidSettings", err)
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{CompanyName: strings.Repeat("A", 201)}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("oversized settings error = %v, want ErrInvalidSettings", err)
	}

	// buildImageSrcAttr rejects non-allowlisted MIME and non-base64 characters.
	if got := buildImageSrcAttr(&storedAsset{MimeType: "image/svg+xml", Data: "PHN2Zz4="}); got != "" {
		t.Fatalf("expected empty attr for svg mime, got %q", got)
	}
	if got := buildImageSrcAttr(&storedAsset{MimeType: "image/png", Data: `abc"onerror=alert(1)`}); got != "" {
		t.Fatalf("expected empty attr for invalid base64 chars, got %q", got)
	}
}

func TestOnlinePaymentModeAndCurrencySettings(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()

	// Default settings return HKD and bank transfer mode.
	initial, err := service.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings initial: %v", err)
	}
	if initial.Currency != DefaultCurrency || initial.PaymentMethod != PaymentMethodBank || initial.HasQR {
		t.Fatalf("unexpected initial settings: %+v", initial)
	}
	if activeCurrency, err := service.GetActiveCurrency(ctx); err != nil || activeCurrency != DefaultCurrency {
		t.Fatalf("GetActiveCurrency initial = %q, err=%v, want %q", activeCurrency, err, DefaultCurrency)
	}

	// Legacy JSON row without currency/paymentMethod fields defaults cleanly to HKD.
	if err := service.upsertSetting(ctx, providerSettingsKey, `{"companyName":"Legacy Co"}`); err != nil {
		t.Fatalf("seed legacy settings JSON: %v", err)
	}
	if activeCurrency, err := service.GetActiveCurrency(ctx); err != nil || activeCurrency != DefaultCurrency {
		t.Fatalf("GetActiveCurrency legacy = %q, err=%v, want %q", activeCurrency, err, DefaultCurrency)
	}

	// Issue a first invoice in default HKD before switching currency.
	hkdInvoice, err := service.Issue(ctx, userID, "100")
	if err != nil {
		t.Fatalf("Issue HKD invoice: %v", err)
	}
	if hkdInvoice.Currency != "HKD" {
		t.Fatalf("hkdInvoice.Currency = %q, want HKD", hkdInvoice.Currency)
	}

	// Upload QR code and configure USD + online payment while retaining bank fields.
	qrPNG := makeTestPNG(t, color.RGBA{R: 30, G: 40, B: 50, A: 255})
	afterUpload, err := service.UploadAsset(ctx, AssetKindQR, qrPNG)
	if err != nil || !afterUpload.HasQR {
		t.Fatalf("UploadAsset(qr): settings=%+v err=%v", afterUpload, err)
	}
	updated, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:          "Global Cloud Ltd",
		Currency:             "usd",
		PaymentMethod:        PaymentMethodOnline,
		BankName:             "Hidden Bank HK",
		AccountNumber:        "000-111-222",
		OnlinePaymentURL:     "https://pay.example.com/checkout?plan=topup",
		OnlinePaymentMessage: "Accept Alipay & WeChat Pay\nInclude <Invoice #> in remark",
	})
	if err != nil {
		t.Fatalf("UpdateSettings(online+USD): %v", err)
	}
	if updated.Currency != "USD" || updated.PaymentMethod != PaymentMethodOnline || !updated.HasQR || updated.OnlinePaymentMessage != "Accept Alipay & WeChat Pay\nInclude <Invoice #> in remark" {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}
	if activeCurrency, err := service.GetActiveCurrency(ctx); err != nil || activeCurrency != "USD" {
		t.Fatalf("GetActiveCurrency = %q, err=%v, want USD", activeCurrency, err)
	}

	usdInvoice, err := service.Issue(ctx, userID, "500")
	if err != nil {
		t.Fatalf("Issue USD online invoice: %v", err)
	}
	if usdInvoice.Currency != "USD" {
		t.Fatalf("usdInvoice.Currency = %q, want USD", usdInvoice.Currency)
	}
	usdHTML, err := service.GetHTML(ctx, usdInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(usd): %v", err)
	}

	wantQRDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(qrPNG)
	for _, required := range []string{
		"Currency: USD",
		"Subtotal (USD)",
		"US$0.00",
		"US$500.00",
		wantQRDataURL,
		`href="https://pay.example.com/checkout?plan=topup"`,
		"Scan to pay",
		"Accept Alipay &amp; WeChat Pay<br />Include &lt;Invoice #&gt; in remark",
	} {
		if !strings.Contains(usdHTML, required) {
			t.Errorf("USD online invoice missing %q", required)
		}
	}
	for _, forbidden := range []string{"Hidden Bank HK", "000-111-222", "HK$", "One credit is equivalent to"} {
		if strings.Contains(usdHTML, forbidden) {
			t.Errorf("USD online invoice should not contain %q", forbidden)
		}
	}

	// Switch back to bank transfer + custom currency (MYR): saved bank info is restored and online info is hidden.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:          "Global Cloud Ltd",
		Currency:             "myr",
		PaymentMethod:        PaymentMethodBank,
		BankName:             "Hidden Bank HK",
		AccountNumber:        "000-111-222",
		OnlinePaymentURL:     "https://pay.example.com/checkout?plan=topup",
		OnlinePaymentMessage: "Accept Alipay & WeChat Pay",
	}); err != nil {
		t.Fatalf("UpdateSettings(bank+MYR): %v", err)
	}
	myrInvoice, err := service.Issue(ctx, userID, "250")
	if err != nil {
		t.Fatalf("Issue MYR bank invoice: %v", err)
	}
	myrHTML, err := service.GetHTML(ctx, myrInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(myr): %v", err)
	}
	for _, required := range []string{
		"Currency: MYR",
		"Subtotal (MYR)",
		"MYR 0.00",
		"MYR 250.00",
		"Hidden Bank HK",
		"000-111-222",
	} {
		if !strings.Contains(myrHTML, required) {
			t.Errorf("MYR bank invoice missing %q", required)
		}
	}
	if strings.Contains(myrHTML, "pay.example.com") || strings.Contains(myrHTML, wantQRDataURL) || strings.Contains(myrHTML, "Alipay") {
		t.Errorf("MYR bank invoice unexpectedly rendered online payment details")
	}

	// List retains each invoice's historical currency.
	listed, err := service.List(ctx, userID, false)
	if err != nil || len(listed) != 3 {
		t.Fatalf("List = %+v, err=%v", listed, err)
	}
	gotCurrencies := map[string]string{}
	for _, item := range listed {
		gotCurrencies[item.InvoiceNumber] = item.Currency
	}
	if gotCurrencies[hkdInvoice.InvoiceNumber] != "HKD" ||
		gotCurrencies[usdInvoice.InvoiceNumber] != "USD" ||
		gotCurrencies[myrInvoice.InvoiceNumber] != "MYR" {
		t.Fatalf("historical currencies mismatch: %+v", gotCurrencies)
	}

	// QR-only online mode (no URL) in CNY renders CN¥ and QR without Payment URL label.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:   "Global Cloud Ltd",
		Currency:      "CNY",
		PaymentMethod: PaymentMethodOnline,
	}); err != nil {
		t.Fatalf("UpdateSettings(qr-only CNY): %v", err)
	}
	qrOnlyInvoice, err := service.Issue(ctx, userID, "88")
	if err != nil {
		t.Fatalf("Issue qr-only invoice: %v", err)
	}
	qrOnlyHTML, err := service.GetHTML(ctx, qrOnlyInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(qr-only): %v", err)
	}
	for _, required := range []string{"CN¥88.00", "Currency: CNY", wantQRDataURL, "Scan to pay"} {
		if !strings.Contains(qrOnlyHTML, required) {
			t.Errorf("QR-only CNY invoice missing %q", required)
		}
	}
	if strings.Contains(qrOnlyHTML, "Payment URL") {
		t.Errorf("QR-only invoice should not render Payment URL section")
	}

	// Delete QR code and verify URL-only online mode (with http:// and query ampersands) in JPY.
	afterDelete, err := service.DeleteAsset(ctx, AssetKindQR)
	if err != nil || afterDelete.HasQR {
		t.Fatalf("DeleteAsset(qr): settings=%+v err=%v", afterDelete, err)
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:      "Global Cloud Ltd",
		Currency:         "JPY",
		PaymentMethod:    PaymentMethodOnline,
		OnlinePaymentURL: `http://pay.example.com/checkout?a=1&b=2&tag="topup"`,
	}); err != nil {
		t.Fatalf("UpdateSettings(url-only JPY): %v", err)
	}
	urlOnlyInvoice, err := service.Issue(ctx, userID, "1000")
	if err != nil {
		t.Fatalf("Issue url-only invoice: %v", err)
	}
	urlOnlyHTML, err := service.GetHTML(ctx, urlOnlyInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(url-only): %v", err)
	}
	for _, required := range []string{
		"JP¥1,000.00",
		"Currency: JPY",
		"Payment URL",
		`href="http://pay.example.com/checkout?a=1&amp;b=2&amp;tag=%22topup%22"`,
	} {
		if !strings.Contains(urlOnlyHTML, required) {
			t.Errorf("URL-only JPY invoice missing %q", required)
		}
	}
	if strings.Contains(urlOnlyHTML, "Scan to pay") || strings.Contains(urlOnlyHTML, wantQRDataURL) {
		t.Errorf("URL-only invoice should not render QR section")
	}

	// Message-only online mode (no URL, no QR) still renders Payment instructions with the message.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:          "Global Cloud Ltd",
		Currency:             "SGD",
		PaymentMethod:        PaymentMethodOnline,
		OnlinePaymentMessage: "Accept PayNow & Alipay",
	}); err != nil {
		t.Fatalf("UpdateSettings(message-only SGD): %v", err)
	}
	msgOnly, err := service.Issue(ctx, userID, "75")
	if err != nil {
		t.Fatalf("Issue message-only invoice: %v", err)
	}
	msgOnlyHTML, err := service.GetHTML(ctx, msgOnly.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(message-only): %v", err)
	}
	for _, required := range []string{"Payment instructions", "Accept PayNow &amp; Alipay", "S$75.00"} {
		if !strings.Contains(msgOnlyHTML, required) {
			t.Errorf("message-only SGD invoice missing %q", required)
		}
	}
	if strings.Contains(msgOnlyHTML, "Payment URL") || strings.Contains(msgOnlyHTML, "Scan to pay") {
		t.Errorf("message-only invoice should not render URL or QR section")
	}

	// Verify online mode with empty URL, QR, and message omits Payment instructions.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:   "Global Cloud Ltd",
		Currency:      "EUR",
		PaymentMethod: PaymentMethodOnline,
	}); err != nil {
		t.Fatalf("UpdateSettings(empty online): %v", err)
	}
	emptyOnline, err := service.Issue(ctx, userID, "50")
	if err != nil {
		t.Fatalf("Issue empty online invoice: %v", err)
	}
	emptyOnlineHTML, err := service.GetHTML(ctx, emptyOnline.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(empty online): %v", err)
	}
	if strings.Contains(emptyOnlineHTML, "Payment instructions") {
		t.Errorf("empty online payment mode should omit payment instructions panel")
	}
	if !strings.Contains(emptyOnlineHTML, "€50.00") {
		t.Errorf("EUR invoice missing €50.00")
	}

	// Validation checks: invalid currency, invalid payment method, invalid/unsafe URL, invalid message.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{OnlinePaymentMessage: "Bad\x00Message"}); !errors.Is(err, ErrInvalidSettings) {
		t.Errorf("nul byte message error = %v, want ErrInvalidSettings", err)
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{OnlinePaymentMessage: strings.Repeat("M", maxOnlinePaymentMessageLen+1)}); !errors.Is(err, ErrInvalidSettings) {
		t.Errorf("oversized message error = %v, want ErrInvalidSettings", err)
	}
	for _, badCurrency := range []string{"A", "US$", "123", "ABCDEFGHIJK"} {
		if _, err := service.UpdateSettings(ctx, ProviderSettings{Currency: badCurrency}); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("Currency %q error = %v, want ErrInvalidCurrency", badCurrency, err)
		}
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{PaymentMethod: "crypto"}); !errors.Is(err, ErrInvalidPaymentMethod) {
		t.Errorf("PaymentMethod crypto error = %v, want ErrInvalidPaymentMethod", err)
	}
	for _, badURL := range []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"ftp://pay.example.com",
		"not-a-url",
		"https://",
		"https://pay.example.com/with space",
		"https://pay.example.com/\u00a0nbsp",
		"https://stripe.com@evil.example.com/pay",
		"https://user:pass@pay.example.com/pay",
		"https://pay.example.com/" + strings.Repeat("a", maxOnlinePaymentURLLen),
	} {
		if _, err := service.UpdateSettings(ctx, ProviderSettings{OnlinePaymentURL: badURL}); !errors.Is(err, ErrInvalidPaymentURL) {
			t.Errorf("OnlinePaymentURL %q error = %v, want ErrInvalidPaymentURL", badURL, err)
		}
	}
}

func TestCurrencyPerCreditRateConversionAndValidation(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()
	service.now = func() time.Time {
		return time.Date(2026, time.December, 16, 4, 0, 0, 0, time.UTC)
	}

	// Default pricing is HKD at 1:1.
	initialPricing, err := service.GetActivePricing(ctx)
	if err != nil {
		t.Fatalf("GetActivePricing initial: %v", err)
	}
	if initialPricing.Currency != DefaultCurrency || initialPricing.CurrencyPerCredit != DefaultCurrencyPerCredit {
		t.Fatalf("unexpected initial pricing: %+v", initialPricing)
	}

	// Canonicalization & display formatting cases.
	for _, tc := range []struct {
		raw       string
		canonical string
		display   string
	}{
		{"", "1", "1.00"},
		{"1.00", "1", "1.00"},
		{"7.8", "7.8", "7.80"},
		{"07.80", "7.8", "7.80"},
		{"0.128200", "0.1282", "0.1282"},
		{"0.000001", "0.000001", "0.000001"},
		{"150", "150", "150.00"},
		{"1000.5", "1000.5", "1,000.50"},
		{"1000000", "1000000", "1,000,000.00"},
		{"1000000.000000", "1000000", "1,000,000.00"},
	} {
		canonical, micros, err := parseCurrencyPerCredit(tc.raw)
		if err != nil {
			t.Fatalf("parseCurrencyPerCredit(%q) unexpected error: %v", tc.raw, err)
		}
		if canonical != tc.canonical {
			t.Errorf("parseCurrencyPerCredit(%q) canonical = %q, want %q", tc.raw, canonical, tc.canonical)
		}
		if gotDisplay := formatCurrencyPerCreditDisplay(micros); gotDisplay != tc.display {
			t.Errorf("formatCurrencyPerCreditDisplay(%q) = %q, want %q", tc.raw, gotDisplay, tc.display)
		}
	}

	// Invalid rates must be rejected.
	for _, bad := range []string{"0", "0.00", "-1", "+1", ".5", "1.", "1.1234567", "1000000.000001", "1000000.01", "1000001", "1,000", "1e2", "abc"} {
		if _, err := service.UpdateSettings(ctx, ProviderSettings{CurrencyPerCredit: bad}); !errors.Is(err, ErrInvalidCurrencyPerCredit) {
			t.Errorf("UpdateSettings(CurrencyPerCredit=%q) error = %v, want ErrInvalidCurrencyPerCredit", bad, err)
		}
	}

	// Exact fixed-point arithmetic (avoiding IEEE-754 bugs like 100 * 1.15) & half-up rounding.
	for _, tc := range []struct {
		credits int64
		rate    string
		want    string
	}{
		{100, "7.8", "780.00"},
		{100, "1.15", "115.00"},
		{1, "0.125", "0.13"},
		{1, "0.1249", "0.12"},
		{1, "0.005", "0.01"},
		{1000, "0.1282", "128.20"},
		{10, "0.001", "0.01"},
	} {
		_, micros, err := parseCurrencyPerCredit(tc.rate)
		if err != nil {
			t.Fatalf("parse rate %q: %v", tc.rate, err)
		}
		cents, err := calculateInvoiceTotalCents(tc.credits*100, micros)
		if err != nil {
			t.Fatalf("calculateInvoiceTotalCents(%d, %q) error: %v", tc.credits, tc.rate, err)
		}
		if got := formatCreditAmount(cents); got != tc.want {
			t.Errorf("credits=%d rate=%s -> %q, want %q", tc.credits, tc.rate, got, tc.want)
		}
	}

	// Configure USD at 0.1282 per credit and issue an invoice.
	updated, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:       "Rate Test Co",
		Currency:          "USD",
		CurrencyPerCredit: "0.128200",
	})
	if err != nil {
		t.Fatalf("UpdateSettings(USD 0.1282): %v", err)
	}
	if updated.CurrencyPerCredit != "0.1282" {
		t.Fatalf("updated.CurrencyPerCredit = %q, want 0.1282", updated.CurrencyPerCredit)
	}
	pricing, err := service.GetActivePricing(ctx)
	if err != nil || pricing.Currency != "USD" || pricing.CurrencyPerCredit != "0.1282" {
		t.Fatalf("GetActivePricing = %+v, err=%v", pricing, err)
	}

	usdInvoice, err := service.Issue(ctx, userID, "1000")
	if err != nil {
		t.Fatalf("Issue USD 1000 credits: %v", err)
	}
	if usdInvoice.CreditQuantity != "1,000" || usdInvoice.CreditAmount != "128.20" || usdInvoice.Currency != "USD" || usdInvoice.CurrencyPerCredit != "0.1282" {
		t.Fatalf("unexpected usdInvoice: %+v", usdInvoice)
	}
	usdHTML, err := service.GetHTML(ctx, usdInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(usd): %v", err)
	}
	for _, required := range []string{
		`class="table-rate">Rate: 1 credit = US$0.1282`,
		`class="table-currency">Currency: USD`,
		"<td>1,000</td>",
		"US$128.20",
	} {
		if !strings.Contains(usdHTML, required) {
			t.Errorf("USD converted invoice missing %q", required)
		}
	}

	// Change rate to HKD 7.8; previously issued USD invoice remains immutable in list and HTML.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{
		CompanyName:       "Rate Test Co",
		Currency:          "HKD",
		CurrencyPerCredit: "7.80",
	}); err != nil {
		t.Fatalf("UpdateSettings(HKD 7.8): %v", err)
	}
	usdHTMLAfterRateChange, err := service.GetHTML(ctx, usdInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(usd after rate change): %v", err)
	}
	if usdHTMLAfterRateChange != usdHTML {
		t.Fatal("previously issued USD invoice HTML mutated after settings update")
	}
	hkdInvoice, err := service.Issue(ctx, userID, "100")
	if err != nil {
		t.Fatalf("Issue HKD 100 credits: %v", err)
	}
	if hkdInvoice.CreditQuantity != "100" || hkdInvoice.CreditAmount != "780.00" || hkdInvoice.Currency != "HKD" || hkdInvoice.CurrencyPerCredit != "7.8" {
		t.Fatalf("unexpected hkdInvoice: %+v", hkdInvoice)
	}
	hkdHTML, err := service.GetHTML(ctx, hkdInvoice.InvoiceNumber, userID, false)
	if err != nil {
		t.Fatalf("GetHTML(hkd): %v", err)
	}
	for _, required := range []string{
		`class="table-rate">Rate: 1 credit = HK$7.80`,
		`class="table-currency">Currency: HKD`,
		"<td>100</td>",
		"HK$780.00",
	} {
		if !strings.Contains(hkdHTML, required) {
			t.Errorf("HKD converted invoice missing %q", required)
		}
	}

	// Simulate a pre-migration legacy row where total_amount_cents is NULL.
	if _, err := service.db.ExecContext(ctx, `
		INSERT INTO invoices (invoice_number, user_id, credit_amount_cents, total_amount_cents, currency, currency_per_credit, issued_at, rendered_html)
		VALUES (?, ?, ?, NULL, 'HKD', '', ?, '<html/>')`,
		"I2026080101", userID, int64(50000), time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC),
	); err != nil {
		t.Fatalf("insert legacy invoice row: %v", err)
	}

	listed, err := service.List(ctx, userID, false)
	if err != nil || len(listed) != 3 {
		t.Fatalf("List = %+v, err=%v", listed, err)
	}
	byNumber := map[string]Invoice{}
	for _, item := range listed {
		byNumber[item.InvoiceNumber] = item
	}
	if got := byNumber[usdInvoice.InvoiceNumber]; got.CreditQuantity != "1,000" || got.CreditAmount != "128.20" || got.Currency != "USD" || got.CurrencyPerCredit != "0.1282" {
		t.Errorf("listed usdInvoice mismatch: %+v", got)
	}
	if got := byNumber[hkdInvoice.InvoiceNumber]; got.CreditQuantity != "100" || got.CreditAmount != "780.00" || got.Currency != "HKD" || got.CurrencyPerCredit != "7.8" {
		t.Errorf("listed hkdInvoice mismatch: %+v", got)
	}
	if got := byNumber["I2026080101"]; got.CreditQuantity != "500" || got.CreditAmount != "500.00" || got.Currency != "HKD" || got.CurrencyPerCredit != "1" {
		t.Errorf("listed legacy invoice mismatch: %+v", got)
	}

	// Out-of-bounds calculated totals return clear errors without consuming daily sequence numbers.
	if _, err := service.UpdateSettings(ctx, ProviderSettings{Currency: "USD", CurrencyPerCredit: "0.004999"}); err != nil {
		t.Fatalf("UpdateSettings(0.004999): %v", err)
	}
	if _, err := service.Issue(ctx, userID, "1"); !errors.Is(err, ErrInvoiceTotalTooSmall) {
		t.Fatalf("tiny total error = %v, want ErrInvoiceTotalTooSmall", err)
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{Currency: "JPY", CurrencyPerCredit: "1000000"}); err != nil {
		t.Fatalf("UpdateSettings(1000000): %v", err)
	}
	if _, err := service.Issue(ctx, userID, "999999999"); !errors.Is(err, ErrInvoiceTotalTooLarge) {
		t.Fatalf("huge total error = %v, want ErrInvoiceTotalTooLarge", err)
	}
	if _, err := service.UpdateSettings(ctx, ProviderSettings{Currency: "JPY", CurrencyPerCredit: "1000"}); err != nil {
		t.Fatalf("UpdateSettings(1000): %v", err)
	}
	// Next valid invoice gets sequence 03 (proving the two failed issuances did not burn sequence numbers).
	nextValid, err := service.Issue(ctx, userID, "10")
	if err != nil {
		t.Fatalf("Issue after failed totals: %v", err)
	}
	if nextValid.InvoiceNumber != "I2026121603" || nextValid.CreditAmount != "10,000.00" {
		t.Fatalf("nextValid = %+v, want I2026121603 with 10,000.00", nextValid)
	}

	// Setting only a non-1:1 rate (even in default HKD with no company/bank info) counts as configured provider state.
	onlyRate := storedProviderSettings{Currency: DefaultCurrency, CurrencyPerCredit: "7.8"}
	if onlyRate.isEmpty() {
		t.Fatalf("expected storedProviderSettings with non-1:1 rate to be non-empty")
	}
}

func TestUserSelfIssueToggleAndTargetValidation(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()
	service.now = func() time.Time {
		return time.Date(2026, time.December, 16, 4, 0, 0, 0, time.UTC)
	}

	authSvc := webauth.NewService(webauth.NewStore(service.db))
	admin, err := authSvc.CreateUser(ctx, "invoice-admin", "strong-password", webauth.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}

	// Default settings disallow user self-issuance and do not override custom directory templates when toggled.
	initial, err := service.GetSettings(ctx)
	if err != nil || initial.AllowUserSelfIssue {
		t.Fatalf("initial settings = %+v, err=%v, want AllowUserSelfIssue=false", initial, err)
	}
	pricing, err := service.GetActivePricing(ctx)
	if err != nil || pricing.AllowUserSelfIssue {
		t.Fatalf("initial pricing = %+v, err=%v, want AllowUserSelfIssue=false", pricing, err)
	}
	if _, err := service.IssueForSelf(ctx, userID, "100"); !errors.Is(err, ErrUserSelfIssueDisabled) {
		t.Fatalf("IssueForSelf default error = %v, want ErrUserSelfIssueDisabled", err)
	}

	// Target user validation: empty, missing, and admin targets are rejected without burning sequences.
	if _, err := service.Issue(ctx, "", "100"); !errors.Is(err, ErrTargetUserRequired) {
		t.Fatalf("empty target error = %v, want ErrTargetUserRequired", err)
	}
	if _, err := service.Issue(ctx, "missing-user-id", "100"); !errors.Is(err, ErrTargetUserNotFound) {
		t.Fatalf("missing target error = %v, want ErrTargetUserNotFound", err)
	}
	if _, err := service.Issue(ctx, admin.ID, "100"); !errors.Is(err, ErrInvalidTargetUser) {
		t.Fatalf("admin target error = %v, want ErrInvalidTargetUser", err)
	}

	// Admin-side Issue succeeds even when AllowUserSelfIssue is false, and gets sequence 01 + username populated.
	adminIssued, err := service.Issue(ctx, userID, "250")
	if err != nil {
		t.Fatalf("admin Issue failed: %v", err)
	}
	if adminIssued.InvoiceNumber != "I2026121601" || adminIssued.Username != "invoice-user" || adminIssued.CreditQuantity != "250" {
		t.Fatalf("unexpected adminIssued: %+v", adminIssued)
	}

	// Permission flag alone does not mark provider branding as configured.
	onlySelfIssue := storedProviderSettings{AllowUserSelfIssue: true}
	if !onlySelfIssue.isEmpty() {
		t.Fatalf("expected AllowUserSelfIssue alone not to override custom template directory")
	}

	// Enabling AllowUserSelfIssue allows IssueForSelf; disabling blocks it again.
	updated, err := service.UpdateSettings(ctx, ProviderSettings{AllowUserSelfIssue: true})
	if err != nil || !updated.AllowUserSelfIssue {
		t.Fatalf("UpdateSettings(AllowUserSelfIssue=true) = %+v, err=%v", updated, err)
	}
	pricing, err = service.GetActivePricing(ctx)
	if err != nil || !pricing.AllowUserSelfIssue {
		t.Fatalf("GetActivePricing after enable = %+v, err=%v", pricing, err)
	}
	selfIssued, err := service.IssueForSelf(ctx, userID, "300")
	if err != nil {
		t.Fatalf("IssueForSelf when enabled failed: %v", err)
	}
	if selfIssued.InvoiceNumber != "I2026121602" || selfIssued.Username != "invoice-user" {
		t.Fatalf("unexpected selfIssued: %+v", selfIssued)
	}

	// Legacy JSON row without allowUserSelfIssue defaults cleanly to false.
	if err := service.upsertSetting(ctx, providerSettingsKey, `{"companyName":"Legacy Co"}`); err != nil {
		t.Fatalf("seed legacy settings JSON: %v", err)
	}
	if legacyPricing, err := service.GetActivePricing(ctx); err != nil || legacyPricing.AllowUserSelfIssue {
		t.Fatalf("legacy pricing = %+v, err=%v, want AllowUserSelfIssue=false", legacyPricing, err)
	}
	if _, err := service.IssueForSelf(ctx, userID, "100"); !errors.Is(err, ErrUserSelfIssueDisabled) {
		t.Fatalf("IssueForSelf with legacy settings error = %v, want ErrUserSelfIssueDisabled", err)
	}

	// Enabling AllowUserSelfIssue alone does not override a custom INVOICE_TEMPLATE_DIR.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "invoice-template.html"), []byte("CUSTOM TEMPLATE {{.InvoiceNumber}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image1.png", "image2.png"} {
		if err := os.WriteFile(filepath.Join(dir, "assets", name), makeTestPNG(t, color.Black), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dirService, err := NewServiceWithTemplateDir(service.db, dir)
	if err != nil {
		t.Fatalf("NewServiceWithTemplateDir: %v", err)
	}
	dirService.now = service.now
	if _, err := dirService.UpdateSettings(ctx, ProviderSettings{AllowUserSelfIssue: true}); err != nil {
		t.Fatalf("UpdateSettings(only AllowUserSelfIssue=true): %v", err)
	}
	dirIssued, err := dirService.IssueForSelf(ctx, userID, "50")
	if err != nil {
		t.Fatalf("dirService.IssueForSelf: %v", err)
	}
	dirHTML, err := dirService.GetHTML(ctx, dirIssued.InvoiceNumber, userID, false)
	if err != nil || !strings.Contains(dirHTML, "CUSTOM TEMPLATE "+dirIssued.InvoiceNumber) {
		t.Fatalf("expected custom template to remain active when only AllowUserSelfIssue is toggled, got: %s", dirHTML)
	}

	if _, err := service.UpdateSettings(ctx, ProviderSettings{AllowUserSelfIssue: false}); err != nil {
		t.Fatalf("UpdateSettings(AllowUserSelfIssue=false): %v", err)
	}
	if _, err := service.IssueForSelf(ctx, userID, "100"); !errors.Is(err, ErrUserSelfIssueDisabled) {
		t.Fatalf("IssueForSelf after disable error = %v, want ErrUserSelfIssueDisabled", err)
	}
}

func makeTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode test JPEG: %v", err)
	}
	return buf.Bytes()
}

func makeTestWebPVP8L() []byte {
	// Minimal valid RIFF/WEBP container with a VP8L chunk declaring 2x2 dimensions.
	payload := make([]byte, 10)
	payload[0] = 0x2f // VP8L signature
	// width-1 = 1 (bits 0..13), height-1 = 1 (bits 14..27)
	binary.LittleEndian.PutUint32(payload[1:5], 1|(1<<14))

	buf := make([]byte, 20+len(payload))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(12+len(payload)))
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8L")
	binary.LittleEndian.PutUint32(buf[16:20], uint32(len(payload)))
	copy(buf[20:], payload)
	return buf
}

func makeTestPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return buf.Bytes()
}

func newInvoiceServiceForTest(t *testing.T) (*Service, string) {
	t.Helper()
	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "invoice-test.db"),
	})
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	authService := webauth.NewService(webauth.NewStore(db))
	user, err := authService.CreateUser(context.Background(), "invoice-user", "strong-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	service, err := NewService(db)
	if err != nil {
		t.Fatalf("create invoice service: %v", err)
	}
	return service, user.ID
}

func TestSelfIssueLimitLeavesNumbersForOthers(t *testing.T) {
	service, userID := newInvoiceServiceForTest(t)
	ctx := context.Background()
	service.now = func() time.Time { return time.Date(2026, time.December, 16, 4, 0, 0, 0, time.UTC) }
	if _, err := service.UpdateSettings(ctx, ProviderSettings{AllowUserSelfIssue: true}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	for i := range maxDailySelfIssue {
		if _, err := service.IssueForSelf(ctx, userID, "1"); err != nil {
			t.Fatalf("self-issue %d: %v", i+1, err)
		}
	}
	if _, err := service.IssueForSelf(ctx, userID, "1"); !errors.Is(err, ErrSelfIssueLimit) {
		t.Fatalf("over the limit: error = %v, want ErrSelfIssueLimit", err)
	}

	// The refused request gave its number back, and an administrator is not limited.
	issued, err := service.Issue(ctx, userID, "1")
	if err != nil || issued.InvoiceNumber != "I2026121606" {
		t.Fatalf("admin issue = %+v, err=%v, want I2026121606", issued, err)
	}

	service.now = func() time.Time { return time.Date(2026, time.December, 17, 4, 0, 0, 0, time.UTC) }
	if _, err := service.IssueForSelf(ctx, userID, "1"); err != nil {
		t.Fatalf("self-issue on the next day: %v", err)
	}
}
