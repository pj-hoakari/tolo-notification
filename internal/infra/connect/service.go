package connect

import (
	"context"

	notificationv1 "github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1"
	"github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1/notificationv1connect"
	"github.com/pj-hoakari/tolo-notification/internal/application"
	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

type NotificationService struct {
	notificationv1connect.UnimplementedNotificationServiceHandler
	pushes application.PushUseCases
}

func NewNotificationService(pushes application.PushUseCases) *NotificationService {
	return &NotificationService{
		UnimplementedNotificationServiceHandler: notificationv1connect.UnimplementedNotificationServiceHandler{},
		pushes:                                  pushes,
	}
}

func (s *NotificationService) SendPush(
	ctx context.Context,
	req *notificationv1.SendPushRequest,
) (*notificationv1.SendPushResponse, error) {
	results, err := s.pushes.SendPush(ctx, application.SendPushInput{
		TenantPublicID:   req.GetTenantId(),
		EventPublicID:    req.GetEventId(),
		RecipientUserIDs: req.GetRecipientUserIds(),
		Message: domain.PushMessage{
			Title: req.GetMessage().GetTitle(),
			Body:  req.GetMessage().GetBody(),
			Data:  req.GetMessage().GetData(),
		},
	})
	if err != nil {
		return nil, connectError(ctx, err)
	}

	res := &notificationv1.SendPushResponse{Results: make([]*notificationv1.PushResult, 0, len(results))}

	for _, result := range results {
		status := notificationv1.PushStatus_PUSH_STATUS_SENT
		if result.Failure != domain.NotFailed {
			status = notificationv1.PushStatus_PUSH_STATUS_FAILED
		}

		res.Results = append(res.Results, &notificationv1.PushResult{
			UserId:        result.UserID,
			DeviceId:      result.DeviceID,
			Status:        status,
			FailureReason: string(result.Failure),
		})
	}

	return res, nil
}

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
