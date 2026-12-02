# CLIProxyAPI Native Multi-Tenant Extension

The multi-tenant module is implemented in Go inside the same CLIProxyAPI binary.
It does not require the previous Bun Tenant Gateway or a second TCP port.

## Single-instance endpoints

Admin interface: /management/tenants/
Admin API: /v0/management/tenants/ (the existing CLI Management Key)
Tenant client API: /v1/tenant/ (each user has a dedicated agw_* Bearer Key)

The current /v1/chat/completions, /v1/images, /openai/v1/videos and other
existing CLIProxyAPI routes remain unchanged.

## Capabilities

- Multiple users; independent API keys that can be revoked.
- Three default model categories: text, image, video.
- Model grants and a default model per user and output category.
- Per-user overrides for model prices and quota.
- Fixed request, token, image and video-second credit units.
- Job IDs and idempotency keys with atomic SQLite-free bbolt transactions.
- Rate limits per customer key and per-provider queue concurrency.
- Plugin manifest registration and approval (metadata only, no code execution).
- Durable tasks; interrupted post with unknown outcome is not blindly resent.
- Embedded Vietnamese frontend using the existing shared CSS tokens.

## Implementation details

- internal/tenantcli: native Go package, tests, embedded assets and routes.
- internal/api/server_tenants.go: thin bridge to CLI's existing OpenAI handlers.
- Persisted data file: tenant-platform/tenants.db adjacent to config.yaml.
- Standalone previous Tenant Gateway is not required and should be retired only
  after testing and migration of any customer data.

## Limitations

The new multi-tenant entry point supports text and text-to-image through the
existing CLI handlers. Video and image editing with references deliberately
return HTTP 501 without submitting or charging, pending verification of
multipart inputs, upstream task polling, asset ownership and recoverability.
This is not yet suitable for public or paid resale service.

No paid upstream calls are included in the tests. Do not modify or migrate
production auth/cookies/API keys during offline QA.

See openapi.yaml and plugin.md for API client/adapter guidance.
