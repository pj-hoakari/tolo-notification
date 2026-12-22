package fcm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/errorutils"
	"firebase.google.com/go/v4/messaging"
	"google.golang.org/api/option"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

const (
	maxMessagesPerSend = 500
	androidChannelID   = "proposals"
	androidPriority    = "high"
)

type Sender struct {
	client *messaging.Client
}

func NewSender(ctx context.Context, projectID string, options ...option.ClientOption) (*Sender, error) {
	app, err := firebase.NewApp(ctx, &firebase.Config{
		AuthOverride:     nil,
		DatabaseURL:      "",
		ProjectID:        projectID,
		ServiceAccountID: "",
		StorageBucket:    "",
	}, options...)
	if err != nil {
		return nil, fmt.Errorf("create firebase app: %w", err)
	}

	client, err := app.Messaging(ctx)
	if err != nil {
		return nil, fmt.Errorf("create FCM client: %w", err)
	}

	return &Sender{client: client}, nil
}

func (s *Sender) Send(
	ctx context.Context,
	message domain.PushMessage,
	devices []domain.DeviceToken,
) ([]domain.FailureReason, error) {
	failures := make([]domain.FailureReason, 0, len(devices))

	for chunk := range slices.Chunk(devices, maxMessagesPerSend) {
		messages := make([]*messaging.Message, 0, len(chunk))
		for _, device := range chunk {
			messages = append(messages, newMessage(message, device.FCMToken))
		}

		response, err := s.client.SendEach(ctx, messages)
		if err != nil {
			return nil, fmt.Errorf("send FCM messages: %w", err)
		}

		for i, sent := range response.Responses {
			failure := failureReason(sent.Error)
			failures = append(failures, failure)

			if failure != domain.NotFailed {
				slog.WarnContext(ctx, "FCM send failed",
					"user_id", chunk[i].UserID,
					"device_id", chunk[i].DeviceID,
					"reason", string(failure),
					"error", strings.ReplaceAll(sent.Error.Error(), chunk[i].FCMToken, "[redacted]"))
			}
		}
	}

	return failures, nil
}

func newMessage(message domain.PushMessage, token string) *messaging.Message {
	return &messaging.Message{
		Token:        token, //nolint:staticcheck // clients register an FCM registration token, not an installation ID
		Data:         message.Data,
		Notification: &messaging.Notification{Title: message.Title, Body: message.Body, ImageURL: ""},
		Android: &messaging.AndroidConfig{
			Priority:     androidPriority,
			Notification: &messaging.AndroidNotification{ChannelID: androidChannelID},
		},
	}
}

func failureReason(err error) domain.FailureReason {
	switch {
	case err == nil:
		return domain.NotFailed
	case messaging.IsUnregistered(err):
		return domain.FailureUnregistered
	case errors.Is(err, context.DeadlineExceeded), errorutils.IsDeadlineExceeded(err):
		return domain.FailureTimeout
	default:
		return domain.FailureSend
	}
}
