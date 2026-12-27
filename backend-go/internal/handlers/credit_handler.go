package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

type CreditHandler struct {
	service     *credit.Service
	authService *webauth.Service
}

func NewCreditHandler(service *credit.Service, authService *webauth.Service) *CreditHandler {
	return &CreditHandler{service: service, authService: authService}
}

func RegisterPortalCreditRoutes(webGroup *gin.RouterGroup, adminGroup *gin.RouterGroup, creditHandler *CreditHandler) {
	if creditHandler == nil {
		return
	}

	webGroup.GET("/credits/me", creditHandler.Me)
	webGroup.GET("/credits/transactions", creditHandler.ListTransactions)
	adminGroup.POST("/users/:id/credits", creditHandler.GrantUserCredit)
}

func (h *CreditHandler) Me(c *gin.Context) {
	current := currentWebUser(c)
	if strings.TrimSpace(current.ID) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized", "message": "Invalid or missing web session"})
		return
	}

	summary, err := h.service.GetSummary(c.Request.Context(), current.ID, current.Role)
	if err != nil {
		writeCreditError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"account":      summary.Account,
		"transactions": redactTransactionsForUser(summary.Transactions),
		"total":        summary.Total,
		"hasMore":      summary.HasMore,
	})
}

func (h *CreditHandler) ListTransactions(c *gin.Context) {
	current := currentWebUser(c)
	if strings.TrimSpace(current.ID) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized", "message": "Invalid or missing web session"})
		return
	}

	filter := credit.TransactionFilter{
		Type: strings.TrimSpace(c.Query("type")),
	}
	if current.Role == webauth.RoleAdmin {
		filter.UserID = strings.TrimSpace(c.Query("userId"))
	} else {
		filter.UserID = current.ID
	}

	var err error
	if filter.Limit, err = parseOptionalNonNegativeInt(c.Query("limit")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "invalid limit"})
		return
	}
	if filter.Offset, err = parseOptionalNonNegativeInt(c.Query("offset")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "invalid offset"})
		return
	}

	transactions, total, err := h.service.ListTransactions(c.Request.Context(), filter)
	if err != nil {
		writeCreditError(c, err)
		return
	}
	if current.Role != webauth.RoleAdmin {
		transactions = redactTransactionsForUser(transactions)
	}

	c.JSON(http.StatusOK, gin.H{
		"transactions": transactions,
		"total":        total,
		"hasMore":      total > int64(filter.Offset+len(transactions)),
	})
}

func (h *CreditHandler) GrantUserCredit(c *gin.Context) {
	current := currentWebUser(c)
	if current.Role != webauth.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": "Admin privileges required"})
		return
	}

	var req struct {
		Amount float64 `json:"amount"`
		Remark string  `json:"remark"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	targetID := strings.TrimSpace(c.Param("id"))
	targetRole := ""
	targetStatus := ""
	if h.authService != nil {
		target, err := h.authService.GetUserByID(c.Request.Context(), targetID)
		if err != nil {
			writeWebAuthError(c, err)
			return
		}
		targetID = target.ID
		targetRole = target.Role
		targetStatus = target.Status
	}

	transaction, account, err := h.service.GrantCredit(c.Request.Context(), credit.GrantCreditCommand{
		ActorUserID:  current.ID,
		TargetUserID: targetID,
		TargetRole:   targetRole,
		TargetStatus: targetStatus,
		Amount:       req.Amount,
		Remark:       req.Remark,
	})
	if err != nil {
		writeCreditError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"account":     account,
		"transaction": transaction,
	})
}

func currentWebUser(c *gin.Context) webauth.CurrentUser {
	if value, exists := c.Get(middleware.ContextKeyWebUser); exists {
		if user, ok := value.(webauth.CurrentUser); ok {
			return user
		}
	}
	return webauth.CurrentUser{
		ID:       c.GetString(middleware.ContextKeyWebUserID),
		Username: c.GetString(middleware.ContextKeyWebUsername),
		Role:     c.GetString(middleware.ContextKeyWebUserRole),
	}
}

func parseOptionalNonNegativeInt(value string) (int, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, errors.New("invalid non-negative integer")
	}
	return parsed, nil
}

// redactTransactionsForUser hides who granted credit, and what a check of model degrade detection was.
// The debit itself stays, so that the balances add up.
func redactTransactionsForUser(transactions []credit.Transaction) []credit.Transaction {
	if len(transactions) == 0 {
		return transactions
	}

	redacted := make([]credit.Transaction, len(transactions))
	copy(redacted, transactions)
	for i := range redacted {
		if redacted[i].Type == credit.TransactionTypeGrant {
			redacted[i].ActorUserID = ""
			redacted[i].ActorUsername = ""
		}
		if t := redacted[i]; t.ClientID == requestlog.DegradeCheckClient {
			redacted[i] = credit.Transaction{
				ID: t.ID, UserID: t.UserID, Username: t.Username, Type: t.Type, Amount: t.Amount,
				BalanceBefore: t.BalanceBefore, BalanceAfter: t.BalanceAfter,
				Remark: "System check", RequestTime: t.RequestTime, CreatedAt: t.CreatedAt,
			}
		}
	}
	return redacted
}

func writeCreditError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, credit.ErrAdminRequired):
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": err.Error()})
	case errors.Is(err, credit.ErrInvalidAmount), errors.Is(err, credit.ErrRemarkRequired), errors.Is(err, credit.ErrInvalidCreditTarget):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": err.Error()})
	case errors.Is(err, webauth.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Not Found", "message": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal Server Error", "message": "credit operation failed"})
	}
}
