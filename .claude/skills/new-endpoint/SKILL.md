---
name: new-endpoint
description: Add a TomatoLive HTTP endpoint the standard way (auth role, validation, httpx errors, OpenAPI, tests).
---
1. Write handler tests first: success, 401, 403 (wrong role or other owner), validation 400 with the standard error shape.
2. Handler stays thin: bind and validate, call the service, return via `httpx.Fail` on error. No SQL or Redis in handlers.
3. Guard with `auth.RequireRole`; check ownership against Postgres, not the JWT alone.
4. Add the route to `api/openapi.yaml` and _docs/API.md; the spec-lists-all-routes test must pass.
5. Use stable error codes from the httpx constants file.
