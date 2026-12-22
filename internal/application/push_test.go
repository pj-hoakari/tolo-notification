package application_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"

	"github.com/pj-hoakari/tolo-notification/internal/application"
	"github.com/pj-hoakari/tolo-notification/internal/domain"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

type fakeSender struct {
	failures map[string]domain.FailureReason
	err      error
	hang     bool
	sentTo   []string
	message  domain.PushMessage
}

func (f *fakeSender) Send(
	ctx context.Context,
	message domain.PushMessage,
	devices []domain.DeviceToken,
) ([]domain.FailureReason, error) {
	f.message = message

	failures := make([]domain.FailureReason, 0, len(devices))
	for _, device := range devices {
		f.sentTo = append(f.sentTo, device.FCMToken)
		failures = append(failures, f.failures[device.FCMToken])
	}

	if f.hang {
		<-ctx.Done()

		for i := range failures {
			failures[i] = domain.FailureTimeout
		}
	}

	return failures, f.err
}

func stored(user, device, token string) domain.DeviceToken {
	return domain.DeviceToken{TenantPublicID: testTenant, UserID: user, DeviceID: device, FCMToken: token}
}

func pushTo(users ...string) application.SendPushInput {
	return application.SendPushInput{
		TenantPublicID:   testTenant,
		EventPublicID:    testEvent,
		RecipientUserIDs: users,
		Message:          domain.PushMessage{Title: "title", Body: "body", Data: map[string]string{"kind": "proposal"}},
	}
}

func assertResults(t *testing.T, got []domain.PushResult, want ...domain.PushResult) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Errorf("results = %+v, want %+v", got, want)
	}
}

func TestSendPushReportsEveryDeviceAndEveryRecipientWithoutOne(t *testing.T) {
	t.Parallel()

	elsewhere := stored("user-1", "phone", "token-other-tenant")
	elsewhere.TenantPublicID = "b1b2c3d4e5f60718"
	tokens := &fakeTokens{stored: []domain.DeviceToken{
		stored("user-1", "phone", "token-1"),
		stored("user-1", "tablet", "token-2"),
		stored("user-3", "phone", "token-3"),
		elsewhere,
	}}
	sender := &fakeSender{failures: map[string]domain.FailureReason{"token-2": domain.FailureSend}}

	results, err := application.NewPushService(tokens, sender).SendPush(context.Background(), pushTo("user-1", "user-2", "user-1"))
	if err != nil {
		t.Fatalf("SendPush() error = %v", err)
	}

	assertResults(t, results,
		domain.PushResult{UserID: "user-1", DeviceID: "phone", Failure: domain.NotFailed},
		domain.PushResult{UserID: "user-1", DeviceID: "tablet", Failure: domain.FailureSend},
		domain.PushResult{UserID: "user-2", DeviceID: "", Failure: domain.FailureNoDevice},
	)

	if want := []string{"token-1", "token-2"}; !slices.Equal(sender.sentTo, want) {
		t.Errorf("sent to = %v, want %v", sender.sentTo, want)
	}

	if sender.message.Title != "title" || sender.message.Body != "body" || sender.message.Data["kind"] != "proposal" {
		t.Errorf("message = %+v, want the requested one", sender.message)
	}

	if len(tokens.stored) != 4 {
		t.Errorf("stored = %+v, want no token discarded", tokens.stored)
	}
}

func TestSendPushDiscardsAnUnregisteredToken(t *testing.T) {
	t.Parallel()

	for name, discardErr := range map[string]error{"discarded": nil, "discard fails": errors.New("database gone")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tokens := &fakeTokens{
				stored:     []domain.DeviceToken{stored("user-1", "phone", "token-1"), stored("user-1", "tablet", "token-2")},
				discardErr: discardErr,
			}
			sender := &fakeSender{failures: map[string]domain.FailureReason{"token-1": domain.FailureUnregistered}}

			results, err := application.NewPushService(tokens, sender).SendPush(context.Background(), pushTo("user-1"))
			if err != nil {
				t.Fatalf("SendPush() error = %v", err)
			}

			assertResults(t, results,
				domain.PushResult{UserID: "user-1", DeviceID: "phone", Failure: domain.FailureUnregistered},
				domain.PushResult{UserID: "user-1", DeviceID: "tablet", Failure: domain.NotFailed},
			)

			if gone := !slices.Contains(tokens.stored, stored("user-1", "phone", "token-1")); gone != (discardErr == nil) {
				t.Errorf("token discarded = %v, want %v", gone, discardErr == nil)
			}
		})
	}
}

func TestSendPushAnswersBeforeItsCallerGivesUp(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		tokens := &fakeTokens{stored: []domain.DeviceToken{stored("user-1", "phone", "token-1")}}
		start := time.Now()

		results, err := application.NewPushService(tokens, &fakeSender{hang: true}).SendPush(context.Background(), pushTo("user-1"))
		if err != nil {
			t.Fatalf("SendPush() error = %v", err)
		}

		assertResults(t, results, domain.PushResult{UserID: "user-1", DeviceID: "phone", Failure: domain.FailureTimeout})

		if elapsed := time.Since(start); elapsed >= 5*time.Second {
			t.Errorf("SendPush() took %v, want less than the 5s its caller waits", elapsed)
		}
	})
}

func TestSendPushChecksTheScopeOfTheToken(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		claims internaljwt.Claims
		want   error
	}{
		"no claims":      {internaljwt.Claims{}, nil},
		"same scope":     {internaljwt.Claims{TenantPublicID: testTenant, EventPublicID: testEvent}, nil},
		"another tenant": {internaljwt.Claims{TenantPublicID: "b1b2c3d4e5f60718"}, tenantctx.ErrMismatch},
		"another event":  {internaljwt.Claims{TenantPublicID: testTenant, EventPublicID: "1111111111111111"}, tenantctx.ErrEventMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tokens := &fakeTokens{stored: []domain.DeviceToken{stored("user-1", "phone", "token-1")}}
			sender := &fakeSender{}

			_, err := application.NewPushService(tokens, sender).
				SendPush(internaljwt.ContextWithClaims(context.Background(), tt.claims), pushTo("user-1"))
			if !errors.Is(err, tt.want) {
				t.Errorf("SendPush() error = %v, want %v", err, tt.want)
			}

			if sent := len(sender.sentTo) > 0; sent != (tt.want == nil) {
				t.Errorf("sent = %v, want %v", sent, tt.want == nil)
			}
		})
	}
}

func TestSendPushFailures(t *testing.T) {
	t.Parallel()

	failure := errors.New("unavailable")
	token := []domain.DeviceToken{stored("user-1", "phone", "token-1")}

	for name, tt := range map[string]struct {
		tokens *fakeTokens
		sender *fakeSender
		input  application.SendPushInput
		want   error
	}{
		"invalid input":  {&fakeTokens{}, &fakeSender{}, pushTo(), domain.ErrRecipientsRequired},
		"list tokens":    {&fakeTokens{err: failure}, &fakeSender{}, pushTo("user-1"), failure},
		"sender refuses": {&fakeTokens{stored: token}, &fakeSender{err: failure}, pushTo("user-1"), failure},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := application.NewPushService(tt.tokens, tt.sender).SendPush(context.Background(), tt.input)
			if !errors.Is(err, tt.want) {
				t.Errorf("SendPush() error = %v, want %v", err, tt.want)
			}
		})
	}
}
