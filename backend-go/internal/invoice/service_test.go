package invoice

import (
	"bytes"
	"context"
	"errors"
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
	if first.CreditAmount != "1,000.00" || second.CreditAmount != "2,500.00" {
		t.Fatalf("credit amounts = %q, %q", first.CreditAmount, second.CreditAmount)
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
