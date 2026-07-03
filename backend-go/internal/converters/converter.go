package converters

import (
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

type ResponsesConverter interface {
	ToProviderRequest(sess *session.Session, req *types.ResponsesRequest) (interface{}, error)

	FromProviderResponse(resp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error)

	GetProviderName() string
}
