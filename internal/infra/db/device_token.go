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

func (r *PostgresDeviceTokenRepository) ListByUsers(
	ctx context.Context,
	tenantPublicID string,
	userIDs []string,
) ([]domain.DeviceToken, error) {
	var rows []struct {
		TenantPublicID string `db:"tenant_public_id"`
		UserID         string `db:"user_id"`
		DeviceID       string `db:"device_id"`
		FCMToken       string `db:"fcm_token"`
	}

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT tenant_public_id, user_id, device_id, fcm_token
		FROM device_tokens
		WHERE tenant_public_id = $1 AND user_id = ANY($2)
		ORDER BY user_id, device_id`, tenantPublicID, userIDs); err != nil {
		return nil, fmt.Errorf("select device tokens: %w", err)
	}

	tokens := make([]domain.DeviceToken, 0, len(rows))
	for _, row := range rows {
		tokens = append(tokens, domain.DeviceToken(row))
	}

	return tokens, nil
}

func (r *PostgresDeviceTokenRepository) Discard(ctx context.Context, token domain.DeviceToken) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		DELETE FROM device_tokens
		WHERE tenant_public_id = $1 AND user_id = $2 AND device_id = $3 AND fcm_token = $4`,
		token.TenantPublicID, token.UserID, token.DeviceID, token.FCMToken); err != nil {
		return fmt.Errorf("discard device token: %w", err)
	}

	return nil
}
