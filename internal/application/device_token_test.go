package application_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"

	"github.com/pj-hoakari/tolo-notification/internal/application"
	"github.com/pj-hoakari/tolo-notification/internal/domain"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

const (
	testTenant = "a1b2c3d4e5f60718"
	testEvent  = "0f1e2d3c4b5a6978"
)

func withCaller(tenant, subject string) context.Context {
	return internaljwt.ContextWithClaims(context.Background(), internaljwt.Claims{
		TenantPublicID:   tenant,
		RegisteredClaims: jwt.RegisteredClaims{Subject: subject},
	})
}

type fakeTokens struct {
	stored     []domain.DeviceToken
	err        error
	discardErr error
}

func (f *fakeTokens) Register(_ context.Context, token domain.DeviceToken) error {
	f.stored = append(f.stored, token)

	return f.err
}

func (f *fakeTokens) Unregister(_ context.Context, tenant, user, device string) error {
	f.stored = slices.DeleteFunc(f.stored, func(token domain.DeviceToken) bool {
		return token.TenantPublicID == tenant && token.UserID == user && token.DeviceID == device
	})

	return f.err
}

func (f *fakeTokens) ListByUsers(_ context.Context, tenant string, users []string) ([]domain.DeviceToken, error) {
	var found []domain.DeviceToken

	for _, token := range f.stored {
		if token.TenantPublicID == tenant && slices.Contains(users, token.UserID) {
			found = append(found, token)
		}
	}

	return found, f.err
}

func (f *fakeTokens) Discard(_ context.Context, token domain.DeviceToken) error {
	if f.discardErr != nil {
		return f.discardErr
	}

	f.stored = slices.DeleteFunc(f.stored, func(stored domain.DeviceToken) bool { return stored == token })

	return nil
}

func TestDeviceTokenBelongsToTheCallerOfTheToken(t *testing.T) {
	t.Parallel()

	other := domain.DeviceToken{TenantPublicID: testTenant, UserID: "user-2", DeviceID: "phone", FCMToken: "token-2"}
	tokens := &fakeTokens{stored: []domain.DeviceToken{other}}
	service := application.NewDeviceTokenService(tokens)
	ctx := withCaller(testTenant, "user-1")

	if err := service.Register(ctx, "phone", "token-1"); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	own := domain.DeviceToken{TenantPublicID: testTenant, UserID: "user-1", DeviceID: "phone", FCMToken: "token-1"}
	if want := []domain.DeviceToken{other, own}; !slices.Equal(tokens.stored, want) {
		t.Errorf("stored = %+v, want %+v", tokens.stored, want)
	}

	if err := service.Unregister(ctx, "phone"); err != nil {
		t.Fatalf("Unregister() error = %v", err)
	}

	if want := []domain.DeviceToken{other}; !slices.Equal(tokens.stored, want) {
		t.Errorf("stored after Unregister() = %+v, want %+v", tokens.stored, want)
	}
}

func TestDeviceTokenRejections(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		ctx      context.Context
		deviceID string
		want     error
	}{
		"no tenant":       {withCaller("", "user-1"), "phone", tenantctx.ErrMissing},
		"no subject":      {withCaller(testTenant, ""), "phone", tenantctx.ErrSubjectMissing},
		"empty device ID": {withCaller(testTenant, "user-1"), "", domain.ErrInvalidDeviceID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			service := application.NewDeviceTokenService(&fakeTokens{})

			if err := service.Register(tt.ctx, tt.deviceID, "token"); !errors.Is(err, tt.want) {
				t.Errorf("Register() error = %v, want %v", err, tt.want)
			}

			if err := service.Unregister(tt.ctx, tt.deviceID); !errors.Is(err, tt.want) {
				t.Errorf("Unregister() error = %v, want %v", err, tt.want)
			}
		})
	}
}
