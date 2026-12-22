package fcm

import (
	"context"
	"log/slog"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

type LogSender struct{}

func NewLogSender() *LogSender {
	return &LogSender{}
}

func (s *LogSender) Send(
	ctx context.Context,
	message domain.PushMessage,
	devices []domain.DeviceToken,
) ([]domain.FailureReason, error) {
	for _, device := range devices {
		slog.InfoContext(ctx, "push logged instead of sent",
			"user_id", device.UserID, "device_id", device.DeviceID, "title", message.Title, "data", message.Data)
	}

	return make([]domain.FailureReason, len(devices)), nil
}
