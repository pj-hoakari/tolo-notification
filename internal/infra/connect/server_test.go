package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"
	"github.com/pj-hoakari/internal-jwt-handling/jwks"
	"github.com/pj-hoakari/internal-jwt-handling/jwtgen"
	"github.com/pj-hoakari/internal-jwt-handling/verifier"

	notificationv1 "github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1"
	"github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1/notificationv1connect"
	"github.com/pj-hoakari/tolo-notification/internal/application"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

// newTestJWKSURL serves keys from an httptest endpoint, mirroring the Service
// Gateway publishing its signing keys, and returns the URL to fetch them from.
func newTestJWKSURL(t *testing.T, keys internaljwt.JWKS) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if err := json.NewEncoder(w).Encode(keys); err != nil {
			t.Errorf("encode JWKS: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	return server.URL
}

// newTestVerifier builds a verifier backed by an httptest JWKS endpoint serving
// keys.
func newTestVerifier(t *testing.T, keys internaljwt.JWKS) *verifier.Verifier {
	t.Helper()

	return newTestVerifierForURL(t, newTestJWKSURL(t, keys))
}

func newTestVerifierForURL(t *testing.T, jwksURL string) *verifier.Verifier {
	t.Helper()

	// The cooldowns are collapsed so that a refresh on an unknown kid is never
	// held off within a test run.
	cache, err := jwks.New(jwks.Config{
		URL:             jwksURL,
		RefreshCooldown: time.Nanosecond,
		FailureCooldown: time.Nanosecond,
		RetryBackoff:    []time.Duration{},
	})
	if err != nil {
		t.Fatalf("create JWKS cache: %v", err)
	}

	tokenVerifier, err := verifier.New(DefaultInternalJWTIssuer, DefaultInternalJWTAudience, cache)
	if err != nil {
		t.Fatalf("create internal JWT verifier: %v", err)
	}

	return tokenVerifier
}

const (
	testTenantPublicID = "a1b2c3d4e5f60718"
	testEventPublicID  = "0f1e2d3c4b5a6978"
	testSubject        = "staff-user-1"
)

var tenantToken = jwtgen.Config{
	TokenUse:       internaljwt.TokenUseTenantAccess,
	Subject:        testSubject,
	TenantPublicID: testTenantPublicID,
	Scope:          "tenant.read",
}

func with(config jwtgen.Config, change func(*jwtgen.Config)) jwtgen.Config {
	change(&config)

	return config
}

// mintInternalJWT issues an internal JWT signed by a fresh key, returning the
// Authorization header value and the JWKS document publishing the key.
func mintInternalJWT(t *testing.T, config jwtgen.Config) (string, internaljwt.JWKS) {
	t.Helper()

	config.Issuer = DefaultInternalJWTIssuer
	config.KeyID = "test-key"
	config.TTL = time.Hour

	if config.Audience == "" {
		config.Audience = DefaultInternalJWTAudience
	}

	output, err := jwtgen.Generate(config)
	if err != nil {
		t.Fatalf("generate internal JWT: %v", err)
	}

	return "Bearer " + output.Token, output.JWKS
}

type fakeDeviceTokens struct {
	tenantPublicID, subject, deviceID, fcmToken string
	err                                         error
}

func (f *fakeDeviceTokens) Register(ctx context.Context, deviceID, fcmToken string) error {
	f.tenantPublicID, _ = tenantctx.TenantPublicIDFromContext(ctx)
	f.subject, _ = tenantctx.SubjectFromContext(ctx)
	f.deviceID, f.fcmToken = deviceID, fcmToken

	return f.err
}

func (f *fakeDeviceTokens) Unregister(ctx context.Context, deviceID string) error {
	return f.Register(ctx, deviceID, "")
}

func newTestClient(t *testing.T, routes func(*http.ServeMux)) *connectrpc.Client {
	t.Helper()

	mux := http.NewServeMux()
	routes(mux)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return connectrpc.NewClient(connecthttp.NewTransport(server.Client(), server.URL))
}

func newVerifiedClient(t *testing.T, tokenVerifier *verifier.Verifier, deviceTokens *fakeDeviceTokens) *connectrpc.Client {
	t.Helper()

	return newVerifiedClientFor(t, tokenVerifier, &fakePushes{}, deviceTokens)
}

func newVerifiedClientFor(
	t *testing.T,
	tokenVerifier *verifier.Verifier,
	pushes application.PushUseCases,
	deviceTokens application.DeviceTokenUseCases,
) *connectrpc.Client {
	t.Helper()

	routes, err := RoutesWithVerifier(tokenVerifier, pushes, deviceTokens)
	if err != nil {
		t.Fatalf("RoutesWithVerifier() error = %v", err)
	}

	return newTestClient(t, routes)
}

func authorized(authorization string) context.Context {
	ctx, info := connectrpc.NewClientContext(context.Background())
	if authorization != "" {
		info.RequestHeader().Set("Authorization", authorization)
	}

	return ctx
}

func registerDevice(client *connectrpc.Client, authorization string) error {
	_, err := notificationv1connect.NewDeviceTokenServiceClient(client).RegisterDeviceToken(
		authorized(authorization), &notificationv1.RegisterDeviceTokenRequest{DeviceId: "phone", FcmToken: "token-1"})

	return err
}

func unregisterDevice(client *connectrpc.Client, authorization string) error {
	_, err := notificationv1connect.NewDeviceTokenServiceClient(client).UnregisterDeviceToken(
		authorized(authorization), &notificationv1.UnregisterDeviceTokenRequest{DeviceId: "phone"})

	return err
}

func assertCode(t *testing.T, err error, want connectrpc.Code) {
	t.Helper()

	if got := connectrpc.CodeOf(err); err == nil || got != want {
		t.Errorf("error = %v, want code %v", err, want)
	}
}

func TestRoutesWithJWTSettings(t *testing.T) {
	t.Parallel()

	t.Run("verifies a token against the JWKS the settings locate", func(t *testing.T) {
		t.Parallel()

		authorization, keys := mintInternalJWT(t, tenantToken)

		settings := DefaultJWTSettings()
		settings.JWKSURL = newTestJWKSURL(t, keys)

		routes, err := RoutesWithJWTSettings(settings, &fakePushes{}, &fakeDeviceTokens{})
		if err != nil {
			t.Fatalf("RoutesWithJWTSettings() error = %v", err)
		}

		if err := registerDevice(newTestClient(t, routes), authorization); err != nil {
			t.Errorf("RegisterDeviceToken() error = %v", err)
		}
	})

	t.Run("rejects settings without a JWKS URL", func(t *testing.T) {
		t.Parallel()

		settings := DefaultJWTSettings()
		settings.JWKSURL = ""

		_, err := RoutesWithJWTSettings(settings, &fakePushes{}, &fakeDeviceTokens{})
		if !errors.Is(err, jwks.ErrMissingURL) {
			t.Fatalf("RoutesWithJWTSettings() error = %v, want %v", err, jwks.ErrMissingURL)
		}
	})
}

func TestDeviceTokenRPCsPassTheCallerAndTheRequest(t *testing.T) {
	t.Parallel()

	authorization, keys := mintInternalJWT(t, tenantToken)
	deviceTokens := &fakeDeviceTokens{}
	client := newVerifiedClient(t, newTestVerifier(t, keys), deviceTokens)

	if err := registerDevice(client, authorization); err != nil {
		t.Fatalf("RegisterDeviceToken() error = %v", err)
	}

	if want := (fakeDeviceTokens{testTenantPublicID, testSubject, "phone", "token-1", nil}); *deviceTokens != want {
		t.Errorf("registered = %+v, want %+v", *deviceTokens, want)
	}

	if err := unregisterDevice(client, authorization); err != nil {
		t.Fatalf("UnregisterDeviceToken() error = %v", err)
	}

	if want := (fakeDeviceTokens{testTenantPublicID, testSubject, "phone", "", nil}); *deviceTokens != want {
		t.Errorf("unregistered = %+v, want %+v", *deviceTokens, want)
	}
}

func TestDeviceTokenServiceAuthz(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		token jwtgen.Config
		want  connectrpc.Code
	}{
		"missing scope": {with(tenantToken, func(c *jwtgen.Config) { c.Scope = "tenant.write" }), connectrpc.CodePermissionDenied},
		"event token": {with(tenantToken, func(c *jwtgen.Config) {
			c.TokenUse = internaljwt.TokenUseEventAccess
			c.EventPublicID = testEventPublicID
		}), connectrpc.CodeUnauthenticated},
		"service token":    {jwtgen.Config{TokenUse: internaljwt.TokenUseService, Subject: "tolo-operation"}, connectrpc.CodeUnauthenticated},
		"another audience": {with(tenantToken, func(c *jwtgen.Config) { c.Audience = "other-service" }), connectrpc.CodeUnauthenticated},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			authorization, keys := mintInternalJWT(t, tt.token)
			client := newVerifiedClient(t, newTestVerifier(t, keys), &fakeDeviceTokens{})

			assertCode(t, registerDevice(client, authorization), tt.want)
			assertCode(t, unregisterDevice(client, authorization), tt.want)
		})
	}
}

func TestAuthzRejectsMissingBearerToken(t *testing.T) {
	t.Parallel()

	_, keys := mintInternalJWT(t, tenantToken)

	assertCode(t, registerDevice(newVerifiedClient(t, newTestVerifier(t, keys), &fakeDeviceTokens{}), ""), connectrpc.CodeUnauthenticated)
}

func TestAuthzRejectsUnknownSigningKey(t *testing.T) {
	t.Parallel()

	_, trustedKeys := mintInternalJWT(t, tenantToken)
	for i := range trustedKeys.Keys {
		trustedKeys.Keys[i].KeyID = "other-key"
	}

	foreignAuthorization, _ := mintInternalJWT(t, tenantToken)
	client := newVerifiedClient(t, newTestVerifier(t, trustedKeys), &fakeDeviceTokens{})

	assertCode(t, registerDevice(client, foreignAuthorization), connectrpc.CodeUnauthenticated)
}

func TestAuthzUnavailableWhenJWKSUnreachable(t *testing.T) {
	t.Parallel()

	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(jwksServer.Close)

	authorization, _ := mintInternalJWT(t, tenantToken)
	client := newVerifiedClient(t, newTestVerifierForURL(t, jwksServer.URL), &fakeDeviceTokens{})

	assertCode(t, registerDevice(client, authorization), connectrpc.CodeUnavailable)
}
