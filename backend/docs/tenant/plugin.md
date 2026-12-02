# Guide for AI Agents: native CLI tenant plugin manifests

Create a JSON manifest matching the schema below. Registration does not
execute untrusted scripts. Review any new Go executor in source before compiling.

Required keys:
manifest_version, id, version, engine, provider, models

Each model requires:
id, kind (text/image/video), upstream_model, pool_id,
actions, accepted_mime_types, roles, max_references, max_concurrent,
async_jobs, polling, supports_cancel, supports_idempotency.

Only existing CLIProxyAPI executors can be approved for future activation;
custom-http/local models are metadata-only until a sandbox exists.

Operations are under the existing protected Management API:
POST /v0/management/tenants/plugins
POST /v0/management/tenants/plugins/{id}/approve
POST /v0/management/tenants/plugins/{id}/disable

All new routes, query/input fields and normalized outputs are defined by
docs/tenant/openapi.yaml. Never assume a listed model has functioning image
or video rights until tested using an explicitly approved account.

Never expose management secrets or upstream cookies to tenant clients.
