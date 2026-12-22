CREATE TABLE device_tokens (
    tenant_public_id TEXT NOT NULL CHECK (tenant_public_id <> ''),
    user_id TEXT NOT NULL CHECK (user_id <> ''),
    device_id TEXT NOT NULL CHECK (device_id <> ''),
    fcm_token TEXT NOT NULL UNIQUE CHECK (fcm_token <> ''),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_public_id, user_id, device_id)
);
