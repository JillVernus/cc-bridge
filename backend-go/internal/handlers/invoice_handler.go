package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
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

func (h *InvoiceHandler) Issue(c *gin.Context) {
	current := currentWebUser(c)
	if current.Role != webauth.RoleUser {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": "Only portal users can issue invoices"})
		return
	}

	var req struct {
		CreditAmount string `json:"creditAmount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	issued, err := h.service.Issue(c.Request.Context(), current.ID, req.CreditAmount)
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
	c.JSON(http.StatusOK, gin.H{"invoices": invoices})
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

	c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderedHTML))
}

func (h *InvoiceHandler) Asset(c *gin.Context) {
	data, ok := h.service.Asset(c.Param("name"))
	h.writeAsset(c, data, ok)
}

func (h *InvoiceHandler) LegacyAsset(c *gin.Context) {
	name := map[string]string{"image1.png": "stamp.png", "image2.png": "logo.png"}[c.Param("name")]
	data, ok := h.service.Asset(name)
	h.writeAsset(c, data, ok)
}

func (h *InvoiceHandler) writeAsset(c *gin.Context, data []byte, ok bool) {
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
	case errors.Is(err, invoice.ErrInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": err.Error()})
	case errors.Is(err, invoice.ErrSequenceExhausted):
		c.JSON(http.StatusConflict, gin.H{"error": "Conflict", "message": err.Error()})
	case errors.Is(err, invoice.ErrInvoiceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Not Found", "message": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal Server Error", "message": "invoice operation failed"})
	}
}
