package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/pj-hoakari/tolo-notification/internal/application"
	connectinfra "github.com/pj-hoakari/tolo-notification/internal/infra/connect"
	dbinfra "github.com/pj-hoakari/tolo-notification/internal/infra/db"
	"github.com/pj-hoakari/tolo-notification/internal/infra/fcm"
	"github.com/pj-hoakari/tolo-notification/internal/infra/httpapi"
	"github.com/pj-hoakari/tolo-notification/internal/logging"
	"github.com/pj-hoakari/tolo-notification/internal/telemetry"
)

const (
	defaultAddr       = ":8080"
	defaultLogLevel   = "info"
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		// run() installs the default logger itself, so a failure before that
		// point is reported by slog's own handler on stderr instead.
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger, err := newLogger()
	if err != nil {
		return err
	}

	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := getenv("SERVER_ADDR", defaultAddr)
	jwtSettings := connectinfra.DefaultJWTSettings()
	jwtSettings.JWKSURL = getenv("INTERNAL_JWKS_URL", jwtSettings.JWKSURL)
	jwtSettings.Issuer = getenv("INTERNAL_JWT_ISSUER", jwtSettings.Issuer)
	jwtSettings.Audience = getenv("INTERNAL_JWT_AUDIENCE", jwtSettings.Audience)

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	pushSender, err := newPushSender(ctx)
	if err != nil {
		return err
	}

	shutdownTracing, err := telemetry.Setup(ctx)
	if err != nil {
		return fmt.Errorf("setup tracing: %w", err)
	}
	defer shutdownTracingWithTimeout(shutdownTracing)

	if telemetry.Enabled() {
		slog.Info("tracing enabled", "service", telemetry.ServiceName())
	}

	db, err := dbinfra.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			slog.Error("close database failed", "error", err)
		}
	}()

	deviceTokens := dbinfra.NewPostgresDeviceTokenRepository(db)

	serviceRoutes, err := connectinfra.RoutesWithJWTSettings(
		jwtSettings,
		application.NewPushService(deviceTokens, pushSender),
		application.NewDeviceTokenService(deviceTokens),
	)
	if err != nil {
		return fmt.Errorf("build handler: %w", err)
	}

	handler := httpapi.NewHandler(
		httpapi.HealthRoutes(httpapi.ReadinessCheck{Name: "database", Check: db.PingContext}),
		serviceRoutes,
	)

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		// net/http reports its own failures (a broken connection, a panic in a
		// handler) through this logger, so it goes to the same structured
		// stream as everything else.
		ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}

	serveErr := make(chan error, 1)

	go func() {
		slog.Info("server listening", "addr", addr)

		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err

			return
		}

		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		slog.Info("server shutting down")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		return httpServer.Shutdown(shutdownCtx)
	}
}

// newLogger builds the process logger from the environment. It is the first
// thing run() does, so that everything the service reports afterwards is
// written in the structure Cloud Logging parses.
func newLogger() (*slog.Logger, error) {
	level, err := logging.ParseLevel(getenv("LOG_LEVEL", defaultLogLevel))
	if err != nil {
		return nil, fmt.Errorf("read LOG_LEVEL: %w", err)
	}

	return logging.NewLogger(os.Stdout, logging.Options{
		Level:     level,
		AddSource: false,
		// Without a project the log entries carry the bare trace ID, so Cloud
		// Logging cannot correlate them with the trace.
		ProjectID: os.Getenv("GOOGLE_CLOUD_PROJECT"),
	}), nil
}

func newPushSender(ctx context.Context) (application.PushSender, error) {
	projectID := os.Getenv("FCM_PROJECT_ID")

	logOnly, err := strconv.ParseBool(getenv("PUSH_LOG_ONLY", "false"))
	if err != nil {
		return nil, fmt.Errorf("read PUSH_LOG_ONLY: %w", err)
	}

	switch {
	case projectID != "" && logOnly:
		return nil, errors.New("set only one of FCM_PROJECT_ID and PUSH_LOG_ONLY=true")
	case logOnly:
		slog.Warn("push is log-only; nothing is sent to FCM")

		return fcm.NewLogSender(), nil
	case projectID != "":
		return fcm.NewSender(ctx, projectID)
	default:
		return nil, errors.New("FCM_PROJECT_ID or PUSH_LOG_ONLY=true is required")
	}
}

// shutdownTracingWithTimeout flushes pending spans on a fresh context, because
// the run context is already cancelled once the process starts shutting down.
func shutdownTracingWithTimeout(shutdown telemetry.ShutdownFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		slog.Error("shutdown tracing failed", "error", err)
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}
