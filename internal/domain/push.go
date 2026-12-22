package domain

import (
	"errors"
	"strings"
)

var (
	ErrTenantRequired     = errors.New("tenant public ID is required")
	ErrEventRequired      = errors.New("event ID is required")
	ErrTitleRequired      = errors.New("push title is required")
	ErrRecipientsRequired = errors.New("recipient user IDs are required")
)

type PushMessage struct {
	Title string
	Body  string
	Data  map[string]string
}

type FailureReason string

const (
	NotFailed           FailureReason = ""
	FailureNoDevice     FailureReason = "no_device_token"
	FailureUnregistered FailureReason = "unregistered"
	FailureTimeout      FailureReason = "timeout"
	FailureSend         FailureReason = "send_failed"
)

type PushResult struct {
	UserID   string
	DeviceID string
	Failure  FailureReason
}

type Push struct {
	TenantPublicID   string
	EventPublicID    string
	RecipientUserIDs []string
	Message          PushMessage
}

func NewPush(tenantPublicID, eventPublicID string, recipientUserIDs []string, message PushMessage) (Push, error) {
	tenantPublicID = strings.TrimSpace(tenantPublicID)
	if tenantPublicID == "" {
		return Push{}, ErrTenantRequired
	}

	eventPublicID = strings.TrimSpace(eventPublicID)
	if eventPublicID == "" {
		return Push{}, ErrEventRequired
	}

	if strings.TrimSpace(message.Title) == "" {
		return Push{}, ErrTitleRequired
	}

	recipients := make([]string, 0, len(recipientUserIDs))
	seen := make(map[string]bool, len(recipientUserIDs))

	for _, userID := range recipientUserIDs {
		if strings.TrimSpace(userID) == "" {
			return Push{}, ErrRecipientsRequired
		}

		if !seen[userID] {
			seen[userID] = true
			recipients = append(recipients, userID)
		}
	}

	if len(recipients) == 0 {
		return Push{}, ErrRecipientsRequired
	}

	return Push{
		TenantPublicID:   tenantPublicID,
		EventPublicID:    eventPublicID,
		RecipientUserIDs: recipients,
		Message:          message,
	}, nil
}
