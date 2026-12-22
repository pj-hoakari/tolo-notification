package connect

import (
	"context"
	"reflect"
	"testing"

	connectrpc "connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"
	"github.com/pj-hoakari/internal-jwt-handling/jwtgen"

	notificationv1 "github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1"
	"github.com/pj-hoakari/tolo-notification/gen/tolo/notification/v1/notificationv1connect"
	"github.com/pj-hoakari/tolo-notification/internal/application"
	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

var serviceToken = jwtgen.Config{TokenUse: internaljwt.TokenUseService, Subject: "tolo-operation"}

var userOriginServiceToken = jwtgen.Config{
	TokenUse:       internaljwt.TokenUseService,
	Subject:        "tolo-operation",
	OriginSub:      testSubject,
	Scope:          "events.read",
	TenantPublicID: testTenantPublicID,
	EventPublicID:  testEventPublicID,
}

type fakePushes struct {
	input   application.SendPushInput
	results []domain.PushResult
	err     error
}

func (f *fakePushes) SendPush(_ context.Context, input application.SendPushInput) ([]domain.PushResult, error) {
	f.input = input

	return f.results, f.err
}

type noDevices struct{}

func (noDevices) Register(context.Context, domain.DeviceToken) error       { return nil }
func (noDevices) Unregister(context.Context, string, string, string) error { return nil }
func (noDevices) Discard(context.Context, domain.DeviceToken) error        { return nil }
func (noDevices) ListByUsers(context.Context, string, []string) ([]domain.DeviceToken, error) {
	return nil, nil
}

func pushRequest() *notificationv1.SendPushRequest {
	return &notificationv1.SendPushRequest{
		TenantId:         testTenantPublicID,
		EventId:          testEventPublicID,
		RecipientUserIds: []string{"user-1", "user-2"},
		Message:          &notificationv1.PushMessage{Title: "title", Body: "body", Data: map[string]string{"kind": "proposal"}},
	}
}

func sendPush(
	t *testing.T,
	token jwtgen.Config,
	pushes application.PushUseCases,
	req *notificationv1.SendPushRequest,
) (*notificationv1.SendPushResponse, error) {
	t.Helper()

	authorization, keys := mintInternalJWT(t, token)
	client := newVerifiedClientFor(t, newTestVerifier(t, keys), pushes, &fakeDeviceTokens{})

	return notificationv1connect.NewNotificationServiceClient(client).SendPush(authorized(authorization), req)
}

func TestSendPush(t *testing.T) {
	t.Parallel()

	pushes := &fakePushes{results: []domain.PushResult{
		{UserID: "user-1", DeviceID: "phone", Failure: domain.NotFailed},
		{UserID: "user-2", DeviceID: "", Failure: domain.FailureNoDevice},
	}}

	res, err := sendPush(t, serviceToken, pushes, pushRequest())
	if err != nil {
		t.Fatalf("SendPush() error = %v", err)
	}

	want := &notificationv1.SendPushResponse{Results: []*notificationv1.PushResult{
		{UserId: "user-1", DeviceId: "phone", Status: notificationv1.PushStatus_PUSH_STATUS_SENT},
		{UserId: "user-2", Status: notificationv1.PushStatus_PUSH_STATUS_FAILED, FailureReason: "no_device_token"},
	}}
	if !proto.Equal(res, want) {
		t.Errorf("response = %v, want %v", res, want)
	}

	wantInput := application.SendPushInput{
		TenantPublicID:   testTenantPublicID,
		EventPublicID:    testEventPublicID,
		RecipientUserIDs: []string{"user-1", "user-2"},
		Message:          domain.PushMessage{Title: "title", Body: "body", Data: map[string]string{"kind": "proposal"}},
	}
	if !reflect.DeepEqual(pushes.input, wantInput) {
		t.Errorf("input = %+v, want %+v", pushes.input, wantInput)
	}
}

func TestSendPushRejectsATenantToken(t *testing.T) {
	t.Parallel()

	_, err := sendPush(t, tenantToken, &fakePushes{}, pushRequest())
	assertCode(t, err, connectrpc.CodeUnauthenticated)
}

func TestSendPushAcceptsAUserOriginServiceTokenOfTheSameEvent(t *testing.T) {
	t.Parallel()

	if _, err := sendPush(t, userOriginServiceToken, application.NewPushService(noDevices{}, nil), pushRequest()); err != nil {
		t.Errorf("SendPush() error = %v", err)
	}
}

func TestSendPushChecksClaimsAndInput(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		token  jwtgen.Config
		change func(*notificationv1.SendPushRequest)
		want   connectrpc.Code
	}{
		"tenant differs from the claim": {
			with(userOriginServiceToken, func(c *jwtgen.Config) { c.TenantPublicID = "b1b2c3d4e5f60718" }),
			func(*notificationv1.SendPushRequest) {}, connectrpc.CodePermissionDenied,
		},
		"event differs from the claim": {
			with(userOriginServiceToken, func(c *jwtgen.Config) { c.EventPublicID = "1111111111111111" }),
			func(*notificationv1.SendPushRequest) {}, connectrpc.CodePermissionDenied,
		},
		"no tenant":     {serviceToken, func(r *notificationv1.SendPushRequest) { r.TenantId = "" }, connectrpc.CodeInvalidArgument},
		"no event":      {serviceToken, func(r *notificationv1.SendPushRequest) { r.EventId = "" }, connectrpc.CodeInvalidArgument},
		"no message":    {serviceToken, func(r *notificationv1.SendPushRequest) { r.Message = nil }, connectrpc.CodeInvalidArgument},
		"no recipients": {serviceToken, func(r *notificationv1.SendPushRequest) { r.RecipientUserIds = nil }, connectrpc.CodeInvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := pushRequest()
			tt.change(req)

			_, err := sendPush(t, tt.token, application.NewPushService(noDevices{}, nil), req)
			assertCode(t, err, tt.want)
		})
	}
}
