package connect

import (
	"context"

	notificationv1 "github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1"
	"github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1/notificationv1connect"
	"github.com/pj-hoakari/tolo-notification/internal/application"
)

type DeviceTokenService struct {
	notificationv1connect.UnimplementedDeviceTokenServiceHandler
	deviceTokens application.DeviceTokenUseCases
}

func NewDeviceTokenService(deviceTokens application.DeviceTokenUseCases) *DeviceTokenService {
	return &DeviceTokenService{
		UnimplementedDeviceTokenServiceHandler: notificationv1connect.UnimplementedDeviceTokenServiceHandler{},
		deviceTokens:                           deviceTokens,
	}
}

func (s *DeviceTokenService) RegisterDeviceToken(
	ctx context.Context,
	req *notificationv1.RegisterDeviceTokenRequest,
) (*notificationv1.RegisterDeviceTokenResponse, error) {
	if err := s.deviceTokens.Register(ctx, req.GetDeviceId(), req.GetFcmToken()); err != nil {
		return nil, connectError(ctx, err)
	}

	return &notificationv1.RegisterDeviceTokenResponse{}, nil
}

func (s *DeviceTokenService) UnregisterDeviceToken(
	ctx context.Context,
	req *notificationv1.UnregisterDeviceTokenRequest,
) (*notificationv1.UnregisterDeviceTokenResponse, error) {
	if err := s.deviceTokens.Unregister(ctx, req.GetDeviceId()); err != nil {
		return nil, connectError(ctx, err)
	}

	return &notificationv1.UnregisterDeviceTokenResponse{}, nil
}
