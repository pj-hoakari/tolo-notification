package connect

import (
	"context"
	"errors"
	"log/slog"

	connectrpc "connectrpc.com/connect/v2"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-notification/internal/infra/db"
	"github.com/pj-hoakari/tolo-notification/internal/tenantctx"
)

// errInternal is the only detail a client learns about an internal failure.
var errInternal = errors.New("internal error")

var clientErrors = []struct {
	target  error
	code    connectrpc.Code
	message string
}{
	{domain.ErrInvalidDeviceID, connectrpc.CodeInvalidArgument, "device_id must be 1 to 255 bytes and not blank"},
	{domain.ErrInvalidFCMToken, connectrpc.CodeInvalidArgument, "fcm_token must be 1 to 2048 bytes and not blank"},
	{domain.ErrTenantRequired, connectrpc.CodeInvalidArgument, "tenant_id is required"},
	{domain.ErrEventRequired, connectrpc.CodeInvalidArgument, "event_id is required"},
	{domain.ErrTitleRequired, connectrpc.CodeInvalidArgument, "message.title is required"},
	{domain.ErrRecipientsRequired, connectrpc.CodeInvalidArgument, "recipient_user_ids must name at least one user and no empty ID"},
	{dbinfra.ErrTransactionAborted, connectrpc.CodeAborted, "transaction aborted; retry"},
	{tenantctx.ErrMissing, connectrpc.CodePermissionDenied, "tenant ID is missing from the token"},
	{tenantctx.ErrSubjectMissing, connectrpc.CodePermissionDenied, "subject is missing from the token"},
	{tenantctx.ErrMismatch, connectrpc.CodePermissionDenied, "tenant ID does not match the token"},
	{tenantctx.ErrEventMismatch, connectrpc.CodePermissionDenied, "event ID does not match the token"},
}

func connectError(ctx context.Context, err error) *connectrpc.Error {
	for _, e := range clientErrors {
		if errors.Is(err, e.target) {
			return connectrpc.NewError(e.code, e.message).WithCause(err)
		}
	}

	return InternalError(ctx, err)
}

// InternalError reports a failure the client can do nothing about. The cause is
// written to the server log and replaced by a fixed message, so that no
// internal detail leaves the service. The log handler names the trace of the
// request context on the record, so an operator can find the failure in the
// trace it belongs to.
//
// A cancelled or timed-out request is the client going away rather than a
// server fault, so it keeps its own code and is not logged.
//
// It is exported for the other transports of this process, so that every
// service answers an internal failure the same way.
func InternalError(ctx context.Context, err error) *connectrpc.Error {
	if errors.Is(err, context.Canceled) {
		return connectrpc.NewError(connectrpc.CodeCanceled, "canceled").WithCause(err)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return connectrpc.NewError(connectrpc.CodeDeadlineExceeded, "deadline exceeded").WithCause(err)
	}

	slog.ErrorContext(ctx, "internal error", "error", err)

	return connectrpc.NewError(connectrpc.CodeInternal, "internal error").WithCause(errInternal) //nolint:forbidigo // the one place that builds internal errors
}
