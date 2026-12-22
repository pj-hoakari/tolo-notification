package repository

import (
	"context"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

type DeviceTokenRepository interface {
	Register(ctx context.Context, token domain.DeviceToken) error
	Unregister(ctx context.Context, tenantPublicID, userID, deviceID string) error
	ListByUsers(ctx context.Context, tenantPublicID string, userIDs []string) ([]domain.DeviceToken, error)
	Discard(ctx context.Context, token domain.DeviceToken) error
}
