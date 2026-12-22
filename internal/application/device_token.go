package application

import (
	"context"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
	"github.com/pj-hoakari/tolo-notification/internal/repository"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

type DeviceTokenUseCases interface {
	Register(ctx context.Context, deviceID, fcmToken string) error
	Unregister(ctx context.Context, deviceID string) error
}

type DeviceTokenService struct {
	tokens repository.DeviceTokenRepository
}

func NewDeviceTokenService(tokens repository.DeviceTokenRepository) *DeviceTokenService {
	return &DeviceTokenService{tokens: tokens}
}

func (s *DeviceTokenService) Register(ctx context.Context, deviceID, fcmToken string) error {
	tenantPublicID, userID, err := caller(ctx)
	if err != nil {
		return err
	}

	token, err := domain.NewDeviceToken(tenantPublicID, userID, deviceID, fcmToken)
	if err != nil {
		return err
	}

	return s.tokens.Register(ctx, token)
}

func (s *DeviceTokenService) Unregister(ctx context.Context, deviceID string) error {
	tenantPublicID, userID, err := caller(ctx)
	if err != nil {
		return err
	}

	if err := domain.ValidateDeviceID(deviceID); err != nil {
		return err
	}

	return s.tokens.Unregister(ctx, tenantPublicID, userID, deviceID)
}

func caller(ctx context.Context) (string, string, error) {
	tenantPublicID, ok := tenantctx.TenantPublicIDFromContext(ctx)
	if !ok {
		return "", "", tenantctx.ErrMissing
	}

	userID, ok := tenantctx.SubjectFromContext(ctx)
	if !ok {
		return "", "", tenantctx.ErrSubjectMissing
	}

	return tenantPublicID, userID, nil
}
