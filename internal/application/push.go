package application

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
	"github.com/pj-hoakari/tolo-notification/internal/repository"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

const sendTimeout = 4 * time.Second

type PushSender interface {
	Send(ctx context.Context, message domain.PushMessage, devices []domain.DeviceToken) ([]domain.FailureReason, error)
}

type SendPushInput struct {
	TenantPublicID   string
	EventPublicID    string
	RecipientUserIDs []string
	Message          domain.PushMessage
}

type PushUseCases interface {
	SendPush(ctx context.Context, input SendPushInput) ([]domain.PushResult, error)
}

type PushService struct {
	tokens repository.DeviceTokenRepository
	sender PushSender
}

func NewPushService(tokens repository.DeviceTokenRepository, sender PushSender) *PushService {
	return &PushService{tokens: tokens, sender: sender}
}

func (s *PushService) SendPush(ctx context.Context, input SendPushInput) ([]domain.PushResult, error) {
	push, err := domain.NewPush(input.TenantPublicID, input.EventPublicID, input.RecipientUserIDs, input.Message)
	if err != nil {
		return nil, err
	}

	if err := tenantctx.VerifyOwnership(ctx, push.TenantPublicID); err != nil {
		return nil, err
	}

	if err := tenantctx.VerifyEvent(ctx, push.EventPublicID); err != nil {
		return nil, err
	}

	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	devices, err := s.tokens.ListByUsers(sendCtx, push.TenantPublicID, push.RecipientUserIDs)
	if err != nil {
		return nil, err
	}

	var failures []domain.FailureReason

	if len(devices) > 0 {
		failures, err = s.sender.Send(sendCtx, push.Message, devices)
		if err != nil {
			return nil, fmt.Errorf("send push: %w", err)
		}
	}

	results := make([]domain.PushResult, 0, len(devices))
	reached := make(map[string]bool, len(push.RecipientUserIDs))

	for i, device := range devices {
		reached[device.UserID] = true
		results = append(results, domain.PushResult{UserID: device.UserID, DeviceID: device.DeviceID, Failure: failures[i]})

		if failures[i] == domain.FailureUnregistered {
			if err := s.tokens.Discard(ctx, device); err != nil {
				slog.WarnContext(ctx, "discard unregistered device token failed",
					"user_id", device.UserID, "device_id", device.DeviceID, "error", err)
			}
		}
	}

	for _, userID := range push.RecipientUserIDs {
		if !reached[userID] {
			results = append(results, domain.PushResult{UserID: userID, DeviceID: "", Failure: domain.FailureNoDevice})
		}
	}

	return results, nil
}
