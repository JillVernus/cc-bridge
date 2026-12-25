package apikey

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
)

var ErrInvalidModelAssignment = errors.New("invalid model assignment")

// SetAssignmentChannelResolver supplies the live concrete-channel inventory, including disabled channels.
func (m *Manager) SetAssignmentChannelResolver(resolver func(pool, channelID string) bool) {
	m.mu.Lock()
	m.assignmentChannelResolver = resolver
	m.mu.Unlock()
}

func (vk *ValidatedKey) AssignedChannel(pool, model string) string {
	if vk != nil {
		for _, a := range vk.ModelAssignments {
			if a.Pool == pool && a.Model == model {
				return a.ChannelID
			}
		}
	}
	return ""
}

func (m *Manager) validateModelAssignments(vk *ValidatedKey) error {
	if len(vk.ModelAssignments) == 0 {
		return nil
	}
	m.mu.RLock()
	resolver := m.assignmentChannelResolver
	m.mu.RUnlock()
	vk = m.withOwnerPolicy(vk, "")
	if vk == nil {
		return fmt.Errorf("%w: could not resolve owner policy", ErrInvalidModelAssignment)
	}
	seen := make(map[string]bool)
	for _, a := range vk.ModelAssignments {
		switch a.Pool {
		case "messages", "responses", "gemini", "chat":
		default:
			return fmt.Errorf("%w: unknown API pool", ErrInvalidModelAssignment)
		}
		if strings.TrimSpace(a.Model) == "" || a.Model != strings.TrimSpace(a.Model) || strings.ContainsAny(a.Model, "*?[]") || strings.TrimSpace(a.ChannelID) == "" {
			return fmt.Errorf("%w: exact model and upstream are required", ErrInvalidModelAssignment)
		}
		pair := a.Pool + ":" + a.Model
		if seen[pair] {
			return fmt.Errorf("%w: duplicate pool/model", ErrInvalidModelAssignment)
		}
		seen[pair] = true
		if !vk.CheckEndpointPermission(a.Pool) || !vk.CheckModelPermission(a.Model) {
			return fmt.Errorf("%w: endpoint or model is not allowed", ErrInvalidModelAssignment)
		}
		allowed := vk.GetAllowedChannelsByType(a.Pool)
		if len(allowed) > 0 {
			found := false
			for _, id := range allowed {
				if id == a.ChannelID {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%w: upstream is not allowed", ErrInvalidModelAssignment)
			}
		}
		if resolver != nil && !resolver(a.Pool, a.ChannelID) {
			return fmt.Errorf("%w: upstream does not exist or is composite", ErrInvalidModelAssignment)
		}
	}
	return nil
}

func unmarshalModelAssignments(value sql.NullString) []ModelAssignment {
	var assignments []ModelAssignment
	if value.Valid {
		if err := json.Unmarshal([]byte(value.String), &assignments); err != nil {
			log.Printf("failed to decode model assignments: %v", err)
		}
	}
	return assignments
}
