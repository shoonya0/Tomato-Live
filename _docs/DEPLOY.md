# Deploy

## Local (Docker Compose)
`docker compose up -d --build` starts Postgres 16, Redis 7 and the API on :8080 (`EVAL_ENABLED=true`, migrations run at start).
Check: `curl localhost:8080/healthz`, open `/docs`, then `go run ./cmd/sim -riders 100 -orders 300 -duration 2m`.

## Fly.io
One always-on machine (`fly.toml`: `min_machines_running=1`, no auto-stop). The dispatcher and sweepers run inside the API process, so keep exactly one instance; a free tier that sleeps would stall offers and the 2-minute simulator run.

```
fly apps create tomato-live
fly postgres create --name tomato-db && fly postgres attach tomato-db   # sets DATABASE_URL
fly redis create                                                         # copy the URL
fly secrets set REDIS_URL=... JWT_SECRET=$(openssl rand -hex 32) WEBHOOK_SECRET=whsec_aiopen_r2_test
fly deploy
```
CD: the `deploy` workflow (manual, `workflow_dispatch`) runs `flyctl deploy`; add the `FLY_API_TOKEN` repository secret first.

## Settings
| Env | Default | Note |
|---|---|---|
| DATABASE_URL, REDIS_URL | local compose | secrets on Fly |
| JWT_SECRET | required | random in production |
| WEBHOOK_SECRET | whsec_aiopen_r2_test | brief-mandated test value |
| EVAL_ENABLED | false | true only for grading; exposes /api/eval/actors |
| OFFER_TTL_SECONDS | 30 | offer timeout |
| RIDER_OFFLINE_SECONDS | 60 | silent riders go offline |
| RATE_BURST / RATE_PER_SEC | 120 / 60 | per user |
| RATE_IP_BURST / RATE_IP_PER_SEC | 3000 / 1500 | per IP, before auth |
