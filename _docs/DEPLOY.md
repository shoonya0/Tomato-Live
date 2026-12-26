# Deploy

## Local (Docker Compose)
`docker compose up -d --build` starts Postgres 16, Redis 7 and the API on :8080 (`EVAL_ENABLED=true`, migrations run at start).
Check: `curl localhost:8080/healthz`, open `/docs`, then `go run ./cmd/sim -riders 100 -orders 300 -duration 2m`.

## Render
`render.yaml` is a Blueprint: in Render choose New > Blueprint, select this repo, apply. It creates the web service (Docker build, `/healthz` check) and a Postgres, wires `DATABASE_URL`, and generates `JWT_SECRET`. Redis is not created, because a free account allows one free Key Value: Render asks you for `REDIS_URL`, so paste the **Internal** URL of an existing Key Value in the same region and add `/1` at the end (`redis://red-xxxx:6379/1`) so this app uses its own keyspace. Do not use `FLUSHALL` on a shared instance, and expect eviction if it uses an eviction policy. Later pushes to main deploy automatically.

Keep exactly one web instance: the dispatcher and sweepers run inside the API process.

**Free plan caveats.** A free web service sleeps after 15 idle minutes and takes about a minute to wake, and while asleep nothing dispatches or sweeps. Free Postgres expires after 30 days. For grading, switch the web service to `starter` (set `plan: starter`), so the 2-minute simulator run is never cold-started.

After deploy: `curl https://<service>.onrender.com/healthz`, open `/docs`, then `go run ./cmd/sim -base https://<service>.onrender.com`.

## Settings
| Env | Default | Note |
|---|---|---|
| DATABASE_URL, REDIS_URL | local compose | wired by render.yaml |
| JWT_SECRET | required | random in production |
| WEBHOOK_SECRET | whsec_aiopen_r2_test | brief-mandated test value |
| EVAL_ENABLED | false | true only for grading; exposes /api/eval/actors |
| OFFER_TTL_SECONDS | 30 | offer timeout |
| RIDER_OFFLINE_SECONDS | 60 | silent riders go offline |
| RATE_BURST / RATE_PER_SEC | 120 / 60 | per user |
| RATE_IP_BURST / RATE_IP_PER_SEC | 3000 / 1500 | per IP, before auth |
