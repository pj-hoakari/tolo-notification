package domain

import (
	"errors"
	"strings"
)

const (
	maxDeviceIDBytes = 255
	maxFCMTokenBytes = 2048
)

var (
	ErrInvalidDeviceID = errors.New("invalid device ID")
	ErrInvalidFCMToken = errors.New("invalid FCM token")
)

type DeviceToken struct {
	TenantPublicID string
	UserID         string
	DeviceID       string
	FCMToken       string
}

func NewDeviceToken(tenantPublicID, userID, deviceID, fcmToken string) (DeviceToken, error) {
	if err := ValidateDeviceID(deviceID); err != nil {
		return DeviceToken{}, err
	}

	if !storableText(fcmToken, maxFCMTokenBytes) {
		return DeviceToken{}, ErrInvalidFCMToken
	}

	return DeviceToken{TenantPublicID: tenantPublicID, UserID: userID, DeviceID: deviceID, FCMToken: fcmToken}, nil
}

func ValidateDeviceID(deviceID string) error {
	if !storableText(deviceID, maxDeviceIDBytes) {
		return ErrInvalidDeviceID
	}

	return nil
}

func storableText(value string, maxBytes int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= maxBytes && !strings.ContainsRune(value, 0)
}
