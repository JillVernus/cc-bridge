package handlers

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

const (
	maxInvoiceSettingsJSONBytes = 64 * 1024
	maxInvoiceMultipartOverhead = 64 * 1024
)

type InvoiceHandler struct {
	service *invoice.Service
}

func NewInvoiceHandler(service *invoice.Service) *InvoiceHandler {
	return &InvoiceHandler{service: service}
}

func RegisterPortalInvoiceRoutes(group *gin.RouterGroup, handler *InvoiceHandler, authService *webauth.Service) {
	if handler == nil {
		return
	}
	group.GET("/invoices", handler.List)
	group.POST("/invoices", middleware.RequireCSRF(authService), handler.Issue)
	group.GET("/invoices/:invoiceNumber", handler.View)
	group.GET("/invoice-assets/:name", handler.Asset)
	group.GET("/invoices/assets/:name", handler.LegacyAsset)
}

func RegisterAdminInvoiceRoutes(group *gin.RouterGroup, handler *InvoiceHandler) {
	if handler == nil {
		return
	}
	group.GET("/invoice/settings", handler.GetSettings)
	group.PUT("/invoice/settings", handler.UpdateSettings)
	group.GET("/invoice/settings/assets/:kind", handler.GetSettingsAsset)
	group.POST("/invoice/settings/assets/:kind", handler.UploadAsset)
	group.DELETE("/invoice/settings/assets/:kind", handler.DeleteAsset)
}

func (h *InvoiceHandler) Issue(c *gin.Context) {
	current := currentWebUser(c)
	if current.Role != webauth.RoleAdmin && current.Role != webauth.RoleUser {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": "Forbidden"})
		return
	}

	var req struct {
		UserID       string `json:"userId"`
		CreditAmount string `json:"creditAmount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	var (
		issued *invoice.Invoice
		err    error
	)
	if current.Role == webauth.RoleAdmin {
		issued, err = h.service.Issue(c.Request.Context(), req.UserID, req.CreditAmount)
	} else {
		targetUserID := strings.TrimSpace(req.UserID)
		if targetUserID != "" && targetUserID != current.ID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": "Portal users can only issue invoices for themselves"})
			return
		}
		issued, err = h.service.IssueForSelf(c.Request.Context(), current.ID, req.CreditAmount)
	}
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"invoice": issued})
}

func (h *InvoiceHandler) List(c *gin.Context) {
	current := currentWebUser(c)
	invoices, err := h.service.List(c.Request.Context(), current.ID, current.Role == webauth.RoleAdmin)
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	pricing, err := h.service.GetActivePricing(c.Request.Context())
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"invoices":           invoices,
		"currency":           pricing.Currency,
		"currencyPerCredit":  pricing.CurrencyPerCredit,
		"allowUserSelfIssue": pricing.AllowUserSelfIssue,
	})
}

func (h *InvoiceHandler) View(c *gin.Context) {
	current := currentWebUser(c)
	renderedHTML, err := h.service.GetHTML(
		c.Request.Context(),
		strings.TrimSpace(c.Param("invoiceNumber")),
		current.ID,
		current.Role == webauth.RoleAdmin,
	)
	if err != nil {
		writeInvoiceError(c, err)
		return
	}

	c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderedHTML))
}

// Asset serves legacy filesystem-bundled invoice assets for historical template-based invoices.
func (h *InvoiceHandler) Asset(c *gin.Context) {
	data, ok := h.service.Asset(c.Param("name"))
	h.writeStaticAsset(c, data, ok)
}

func (h *InvoiceHandler) LegacyAsset(c *gin.Context) {
	name := map[string]string{"image1.png": "stamp.png", "image2.png": "logo.png"}[c.Param("name")]
	data, ok := h.service.Asset(name)
	h.writeStaticAsset(c, data, ok)
}

func (h *InvoiceHandler) GetSettings(c *gin.Context) {
	if !requireAdminInvoiceAccess(c) {
		return
	}
	settings, err := h.service.GetSettings(c.Request.Context())
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (h *InvoiceHandler) UpdateSettings(c *gin.Context) {
	if !requireAdminInvoiceAccess(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxInvoiceSettingsJSONBytes)

	var req invoice.ProviderSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Payload Too Large", "message": "Request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	settings, err := h.service.UpdateSettings(c.Request.Context(), req)
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

// GetSettingsAsset serves only admin-uploaded DB branding images for the Invoice Settings UI preview.
func (h *InvoiceHandler) GetSettingsAsset(c *gin.Context) {
	if !requireAdminInvoiceAccess(c) {
		return
	}
	data, contentType, ok, err := h.service.GetDBAsset(c.Request.Context(), c.Param("kind"))
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, contentType, data)
}

func (h *InvoiceHandler) UploadAsset(c *gin.Context) {
	if !requireAdminInvoiceAccess(c) {
		return
	}
	kind, err := invoice.ValidateAssetKind(c.Param("kind"))
	if err != nil {
		writeInvoiceError(c, err)
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, invoice.MaxAssetSizeBytes+maxInvoiceMultipartOverhead)
	defer func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
	}()

	fileHeader, err := c.FormFile("file")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeInvoiceError(c, invoice.ErrAssetTooLarge)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Image file is required"})
		return
	}
	if fileHeader.Size > invoice.MaxAssetSizeBytes {
		writeInvoiceError(c, invoice.ErrAssetTooLarge)
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Unable to read uploaded file"})
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, invoice.MaxAssetSizeBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Unable to read uploaded file"})
		return
	}

	settings, err := h.service.UploadAsset(c.Request.Context(), kind, data)
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (h *InvoiceHandler) DeleteAsset(c *gin.Context) {
	if !requireAdminInvoiceAccess(c) {
		return
	}
	settings, err := h.service.DeleteAsset(c.Request.Context(), c.Param("kind"))
	if err != nil {
		writeInvoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func requireAdminInvoiceAccess(c *gin.Context) bool {
	if currentWebUser(c).Role != webauth.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": "Admin privileges required"})
		return false
	}
	return true
}

func (h *InvoiceHandler) writeStaticAsset(c *gin.Context, data []byte, ok bool) {
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "private, max-age=86400")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "image/png", data)
}

func writeInvoiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, invoice.ErrInvalidAmount),
		errors.Is(err, invoice.ErrInvalidAssetKind),
		errors.Is(err, invoice.ErrInvalidAssetFormat),
		errors.Is(err, invoice.ErrInvalidSettings),
		errors.Is(err, invoice.ErrInvalidCurrency),
		errors.Is(err, invoice.ErrInvalidCurrencyPerCredit),
		errors.Is(err, invoice.ErrInvoiceTotalTooSmall),
		errors.Is(err, invoice.ErrInvoiceTotalTooLarge),
		errors.Is(err, invoice.ErrInvalidPaymentMethod),
		errors.Is(err, invoice.ErrInvalidPaymentURL),
		errors.Is(err, invoice.ErrTargetUserRequired),
		errors.Is(err, invoice.ErrInvalidTargetUser):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": err.Error()})
	case errors.Is(err, invoice.ErrUserSelfIssueDisabled):
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": err.Error()})
	case errors.Is(err, invoice.ErrAssetTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Payload Too Large", "message": err.Error()})
	case errors.Is(err, invoice.ErrSequenceExhausted):
		c.JSON(http.StatusConflict, gin.H{"error": "Conflict", "message": err.Error()})
	case errors.Is(err, invoice.ErrSelfIssueLimit):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too Many Requests", "message": err.Error()})
	case errors.Is(err, invoice.ErrInvoiceNotFound),
		errors.Is(err, invoice.ErrTargetUserNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Not Found", "message": err.Error()})
	default:
		log.Printf("⚠️ invoice operation failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal Server Error", "message": "invoice operation failed"})
	}
}
