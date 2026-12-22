package main

import (
	"strings"
	"testing"

	"github.com/pj-hoakari/tolo-notification/internal/infra/fcm"
)

func TestNewPushSenderRequiresExactlyOneDestination(t *testing.T) {
	for name, tt := range map[string]struct {
		projectID, logOnly, wantErr string
	}{
		"neither":       {"", "", "FCM_PROJECT_ID or PUSH_LOG_ONLY=true is required"},
		"switched off":  {"", "false", "FCM_PROJECT_ID or PUSH_LOG_ONLY=true is required"},
		"both":          {"project", "true", "set only one of FCM_PROJECT_ID and PUSH_LOG_ONLY=true"},
		"not a boolean": {"", "yes please", "read PUSH_LOG_ONLY"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FCM_PROJECT_ID", tt.projectID)
			t.Setenv("PUSH_LOG_ONLY", tt.logOnly)

			if _, err := newPushSender(t.Context()); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("newPushSender() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestNewPushSenderLogOnly(t *testing.T) {
	t.Setenv("FCM_PROJECT_ID", "")
	t.Setenv("PUSH_LOG_ONLY", "true")

	sender, err := newPushSender(t.Context())
	if err != nil {
		t.Fatalf("newPushSender() error = %v", err)
	}

	if _, ok := sender.(*fcm.LogSender); !ok {
		t.Errorf("newPushSender() = %T, want the log-only sender", sender)
	}
}
