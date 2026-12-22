package db

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

const (
	tenantA = "a1b2c3d4e5f60718"
	tenantB = "b1b2c3d4e5f60718"
)

func deviceToken(tenant, user, device, token string) domain.DeviceToken {
	return domain.DeviceToken{TenantPublicID: tenant, UserID: user, DeviceID: device, FCMToken: token}
}

func newTestRepository(t *testing.T) *PostgresDeviceTokenRepository {
	t.Helper()

	if _, err := testDB.Exec(`TRUNCATE device_tokens`); err != nil {
		t.Fatalf("truncate test database: %v", err)
	}

	return NewPostgresDeviceTokenRepository(testDB)
}

func register(t *testing.T, repository *PostgresDeviceTokenRepository, tokens ...domain.DeviceToken) {
	t.Helper()

	for _, token := range tokens {
		if err := repository.Register(context.Background(), token); err != nil {
			t.Fatalf("Register(%+v) error = %v", token, err)
		}
	}
}

func assertStored(t *testing.T, want ...domain.DeviceToken) {
	t.Helper()

	if got := storedTokens(t); !slices.Equal(got, want) {
		t.Errorf("stored tokens = %+v, want %+v", got, want)
	}
}

func storedTokens(t *testing.T) []domain.DeviceToken {
	t.Helper()

	rows, err := testDB.Query(`
		SELECT tenant_public_id, user_id, device_id, fcm_token FROM device_tokens
		ORDER BY tenant_public_id, user_id, device_id`)
	if err != nil {
		t.Fatalf("select device tokens: %v", err)
	}
	defer rows.Close()

	var tokens []domain.DeviceToken

	for rows.Next() {
		var token domain.DeviceToken
		if err := rows.Scan(&token.TenantPublicID, &token.UserID, &token.DeviceID, &token.FCMToken); err != nil {
			t.Fatalf("scan device token: %v", err)
		}

		tokens = append(tokens, token)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("read device tokens: %v", err)
	}

	return tokens
}

func TestRegisterIsIdempotent(t *testing.T) {
	repository := newTestRepository(t)
	token := deviceToken(tenantA, "user-1", "phone", "token-1")

	register(t, repository, token, token)

	assertStored(t, token)
}

func TestRegisterReplacesTheTokenOfTheDevice(t *testing.T) {
	repository := newTestRepository(t)
	register(t, repository, deviceToken(tenantA, "user-1", "phone", "token-1"))

	if _, err := testDB.Exec(`UPDATE device_tokens SET updated_at = '2000-01-01'`); err != nil {
		t.Fatalf("age device token: %v", err)
	}

	register(t, repository, deviceToken(tenantA, "user-1", "phone", "token-2"))

	assertStored(t, deviceToken(tenantA, "user-1", "phone", "token-2"))

	var updatedAt time.Time
	if err := testDB.Get(&updatedAt, `SELECT updated_at FROM device_tokens`); err != nil {
		t.Fatalf("select updated_at: %v", err)
	}

	if updatedAt.Year() == 2000 {
		t.Errorf("updated_at = %v, want it moved by the registration", updatedAt)
	}
}

func TestRegisterTakesTheTokenOverFromItsFormerOwner(t *testing.T) {
	former := deviceToken(tenantA, "user-1", "phone", "token-1")

	for name, next := range map[string]domain.DeviceToken{
		"another user":   deviceToken(tenantA, "user-2", "phone", "token-1"),
		"another tenant": deviceToken(tenantB, "user-1", "phone", "token-1"),
		"another device": deviceToken(tenantA, "user-1", "tablet", "token-1"),
	} {
		t.Run(name, func(t *testing.T) {
			repository := newTestRepository(t)

			register(t, repository, former, next)

			assertStored(t, next)
		})
	}
}

func TestRegisterStoresValuesOfTheMaximumLength(t *testing.T) {
	repository := newTestRepository(t)

	random := func(length int) string {
		var text strings.Builder
		for range length {
			text.WriteByte(byte('!' + rand.IntN('~'-'!')))
		}

		return text.String()
	}

	token, err := domain.NewDeviceToken(tenantA, random(255), random(255), random(2048))
	if err != nil {
		t.Fatalf("NewDeviceToken() error = %v", err)
	}

	register(t, repository, token)

	assertStored(t, token)
}

func TestConcurrentRegistrationOfOneTokenLeavesOneOwner(t *testing.T) {
	repository := newTestRepository(t)

	registerConcurrently(t, repository, func(i int) domain.DeviceToken {
		return deviceToken(tenantA, fmt.Sprintf("user-%d", i%8), "phone", "token-1")
	})

	if got := storedTokens(t); len(got) != 1 || got[0].FCMToken != "token-1" {
		t.Errorf("stored tokens = %+v, want a single owner of token-1", got)
	}
}

func TestConcurrentRegistrationOfOneDeviceKeepsOneToken(t *testing.T) {
	repository := newTestRepository(t)

	registerConcurrently(t, repository, func(i int) domain.DeviceToken {
		return deviceToken(tenantA, "user-1", "phone", fmt.Sprintf("token-%d", i%8))
	})

	if got := storedTokens(t); len(got) != 1 {
		t.Errorf("stored tokens = %+v, want one row for the device", got)
	}
}

func registerConcurrently(t *testing.T, repository *PostgresDeviceTokenRepository, token func(int) domain.DeviceToken) {
	t.Helper()

	var group sync.WaitGroup

	start := make(chan struct{})

	for i := range 64 {
		group.Go(func() {
			<-start

			if err := repository.Register(context.Background(), token(i)); err != nil {
				t.Errorf("Register() error = %v", err)
			}
		})
	}

	close(start)
	group.Wait()
}

func TestUnregisterRemovesOnlyTheNamedDevice(t *testing.T) {
	repository := newTestRepository(t)
	kept := []domain.DeviceToken{
		deviceToken(tenantA, "user-1", "tablet", "token-2"),
		deviceToken(tenantA, "user-2", "phone", "token-3"),
		deviceToken(tenantB, "user-1", "phone", "token-4"),
	}

	register(t, repository, deviceToken(tenantA, "user-1", "phone", "token-1"))
	register(t, repository, kept...)

	for range 2 {
		if err := repository.Unregister(context.Background(), tenantA, "user-1", "phone"); err != nil {
			t.Fatalf("Unregister() error = %v", err)
		}
	}

	assertStored(t, kept...)
}

func TestQueriesAreTracedWithoutTheToken(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previousProvider := otel.GetTracerProvider()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previousProvider) })

	register(t, newTestRepository(t), deviceToken(tenantA, "user-1", "phone", "secret-token"))

	found := false

	for _, span := range recorder.Ended() {
		if text, ok := spanAttribute(span, semconv.DBQueryTextKey); ok && strings.HasPrefix(text, "INSERT INTO device_tokens (") {
			found = true

			if system, _ := spanAttribute(span, semconv.DBSystemNameKey); system != "postgresql" {
				t.Errorf("%s = %q, want %q", semconv.DBSystemNameKey, system, "postgresql")
			}
		}

		for _, attribute := range span.Attributes() {
			if strings.Contains(attribute.Value.Emit(), "secret-token") {
				t.Errorf("span %q attribute %s carries the FCM token", span.Name(), attribute.Key)
			}
		}
	}

	if !found {
		t.Error("no span carries the INSERT statement")
	}
}

func TestListByUsersStaysWithinTheTenantAndTheUsers(t *testing.T) {
	repository := newTestRepository(t)
	wanted := []domain.DeviceToken{
		deviceToken(tenantA, "user-1", "phone", "token-1"),
		deviceToken(tenantA, "user-1", "tablet", "token-2"),
		deviceToken(tenantA, "user-2", "phone", "token-3"),
	}

	register(t, repository, wanted...)
	register(t, repository,
		deviceToken(tenantA, "user-3", "phone", "token-4"),
		deviceToken(tenantB, "user-1", "phone", "token-5"))

	got, err := repository.ListByUsers(context.Background(), tenantA, []string{"user-1", "user-2", "user-9"})
	if err != nil {
		t.Fatalf("ListByUsers() error = %v", err)
	}

	if !slices.Equal(got, wanted) {
		t.Errorf("ListByUsers() = %+v, want %+v", got, wanted)
	}
}

func TestDiscardKeepsATokenRegisteredMeanwhile(t *testing.T) {
	repository := newTestRepository(t)
	stale := deviceToken(tenantA, "user-1", "phone", "token-1")
	fresh := deviceToken(tenantA, "user-1", "phone", "token-2")

	register(t, repository, fresh)

	if err := repository.Discard(context.Background(), stale); err != nil {
		t.Fatalf("Discard() error = %v", err)
	}

	assertStored(t, fresh)

	if err := repository.Discard(context.Background(), fresh); err != nil {
		t.Fatalf("Discard() error = %v", err)
	}

	assertStored(t)
}
