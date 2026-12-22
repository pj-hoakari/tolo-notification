package fcm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/api/option"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
	"github.com/pj-hoakari/tolo-notification/internal/infra/fcm"
)

type redirect struct{ target *url.URL }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Original-Host", req.URL.Host)
	req.URL.Scheme, req.URL.Host = r.target.Scheme, r.target.Host

	return http.DefaultTransport.RoundTrip(req)
}

func newTestSender(t *testing.T, handler http.HandlerFunc) *fcm.Sender {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}

	sender, err := fcm.NewSender(context.Background(), "test-project",
		option.WithHTTPClient(&http.Client{Transport: redirect{target}}))
	if err != nil {
		t.Fatalf("NewSender() error = %v", err)
	}

	return sender
}

func devices(tokens ...string) []domain.DeviceToken {
	var devices []domain.DeviceToken
	for _, token := range tokens {
		devices = append(devices, domain.DeviceToken{UserID: "user-1", DeviceID: "device-of-" + token, FCMToken: token})
	}

	return devices
}

var arrival = domain.PushMessage{
	Title: "New proposal",
	Body:  "Open the app",
	Data:  map[string]string{"kind": "proposal", "event_id": "0f1e2d3c4b5a6978"},
}

func assertFailures(t *testing.T, got []domain.FailureReason, want ...domain.FailureReason) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Errorf("failures = %q, want %q", got, want)
	}
}

func TestSendPostsTheMessageToFCM(t *testing.T) {
	var (
		body     map[string]any
		endpoint string
	)

	sender := newTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		endpoint = r.Method + " " + r.Header.Get("X-Original-Host") + r.URL.Path

		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}

		fmt.Fprint(w, `{"name":"projects/test-project/messages/1"}`)
	})

	failures, err := sender.Send(context.Background(), arrival, devices("token-1"))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	assertFailures(t, failures, domain.NotFailed)

	if want := "POST fcm.googleapis.com/v1/projects/test-project/messages:send"; endpoint != want {
		t.Errorf("endpoint = %q, want %q", endpoint, want)
	}

	want := map[string]any{"message": map[string]any{
		"token":        "token-1",
		"notification": map[string]any{"title": "New proposal", "body": "Open the app"},
		"data":         map[string]any{"kind": "proposal", "event_id": "0f1e2d3c4b5a6978"},
		"android": map[string]any{
			"priority":     "high",
			"notification": map[string]any{"channel_id": "proposals"},
		},
	}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v, want %v", body, want)
	}
}

func TestSendMapsFailuresPerDeviceWithoutLoggingTokens(t *testing.T) {
	var logs bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	var brokenCalls atomic.Int32

	sender := newTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		switch {
		case bytes.Contains(body, []byte("token-gone")):
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND","details":[
				{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`)
		case bytes.Contains(body, []byte("token-broken")):
			brokenCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"code":500,"message":"backend rejected token-broken","status":"INTERNAL"}}`)
		default:
			fmt.Fprint(w, `{"name":"projects/test-project/messages/1"}`)
		}
	})

	failures, err := sender.Send(context.Background(), arrival, devices("token-gone", "token-ok", "token-broken"))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	assertFailures(t, failures, domain.FailureUnregistered, domain.NotFailed, domain.FailureSend)

	if got := brokenCalls.Load(); got != 1 {
		t.Errorf("calls for the failing token = %d, want 1", got)
	}

	if !strings.Contains(logs.String(), "backend rejected [redacted]") {
		t.Errorf("log = %s, want the FCM error with the token redacted", logs.String())
	}
}

func TestSendStopsAtTheDeadlineWhileFCMIsUnavailable(t *testing.T) {
	sender := newTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()

	failures, err := sender.Send(ctx, arrival, devices("token-1"))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	assertFailures(t, failures, domain.FailureTimeout)

	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Errorf("Send() took %v, want it to end with its context", elapsed)
	}
}

func TestSendReachesMoreDevicesThanOneCallTakes(t *testing.T) {
	var calls atomic.Int32

	sender := newTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if body, _ := io.ReadAll(r.Body); bytes.Contains(body, []byte(`"token-500"`)) {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		fmt.Fprint(w, `{"name":"projects/test-project/messages/1"}`)
	})

	tokens := make([]string, 0, 501)
	for i := range 501 {
		tokens = append(tokens, fmt.Sprintf("token-%d", i))
	}

	failures, err := sender.Send(context.Background(), arrival, devices(tokens...))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	want := make([]domain.FailureReason, 501)
	want[500] = domain.FailureSend
	assertFailures(t, failures, want...)

	if got := calls.Load(); got != 501 {
		t.Errorf("FCM calls = %d, want 501", got)
	}
}

func TestLogSenderReportsSentWithoutLoggingTokens(t *testing.T) {
	var logs bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	failures, err := fcm.NewLogSender().Send(context.Background(), arrival,
		[]domain.DeviceToken{{UserID: "user-1", DeviceID: "phone", FCMToken: "secret-token"}})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	assertFailures(t, failures, domain.NotFailed)

	if got := logs.String(); !strings.Contains(got, `"user_id":"user-1"`) || strings.Contains(got, "secret-token") {
		t.Errorf("log = %s, want the user named and the token absent", got)
	}
}
