package db

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

type PostgresDeviceTokenRepository struct {
	db *sqlx.DB
}

func NewPostgresDeviceTokenRepository(db *sqlx.DB) *PostgresDeviceTokenRepository {
	return &PostgresDeviceTokenRepository{db: db}
}

func (r *PostgresDeviceTokenRepository) Register(ctx context.Context, token domain.DeviceToken) error {
	return RunInTransaction(ctx, r.db, func(ctx context.Context) error {
		executor := Executor(ctx, r.db)

		if _, err := executor.ExecContext(ctx, `
			SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, token.FCMToken); err != nil {
			return fmt.Errorf("lock FCM token: %w", err)
		}

		if _, err := executor.ExecContext(ctx, `
			DELETE FROM device_tokens
			WHERE fcm_token = $4
				AND (tenant_public_id, user_id, device_id) <> ($1, $2, $3)`,
			token.TenantPublicID, token.UserID, token.DeviceID, token.FCMToken); err != nil {
			return fmt.Errorf("remove former owner of FCM token: %w", err)
		}

		if _, err := executor.ExecContext(ctx, `
			INSERT INTO device_tokens (tenant_public_id, user_id, device_id, fcm_token)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_public_id, user_id, device_id) DO UPDATE
			SET fcm_token = EXCLUDED.fcm_token, updated_at = now()`,
			token.TenantPublicID, token.UserID, token.DeviceID, token.FCMToken); err != nil {
			return fmt.Errorf("upsert device token: %w", err)
		}

		return nil
	})
}

func (r *PostgresDeviceTokenRepository) Unregister(ctx context.Context, tenantPublicID, userID, deviceID string) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		DELETE FROM device_tokens
		WHERE tenant_public_id = $1 AND user_id = $2 AND device_id = $3`,
		tenantPublicID, userID, deviceID); err != nil {
		return fmt.Errorf("delete device token: %w", err)
	}

	return nil
}
