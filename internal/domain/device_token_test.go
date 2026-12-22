package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

func TestNewDeviceTokenValidatesInput(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		deviceID string
		fcmToken string
		want     error
	}{
		"longest values":   {strings.Repeat("d", 255), strings.Repeat("t", 2048), nil},
		"empty device ID":  {"", "token", domain.ErrInvalidDeviceID},
		"blank device ID":  {" ", "token", domain.ErrInvalidDeviceID},
		"long device ID":   {strings.Repeat("d", 256), "token", domain.ErrInvalidDeviceID},
		"NUL in device ID": {"a\x00b", "token", domain.ErrInvalidDeviceID},
		"empty FCM token":  {"phone", "", domain.ErrInvalidFCMToken},
		"long FCM token":   {"phone", strings.Repeat("t", 2049), domain.ErrInvalidFCMToken},
		"NUL in FCM token": {"phone", "a\x00b", domain.ErrInvalidFCMToken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := domain.NewDeviceToken("tenant", "user", tt.deviceID, tt.fcmToken)
			if !errors.Is(err, tt.want) {
				t.Errorf("NewDeviceToken() error = %v, want %v", err, tt.want)
			}
		})
	}
}
