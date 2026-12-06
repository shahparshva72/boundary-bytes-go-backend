# AGENTS.md - boundary-bytes-go-backend

## Commands
- **Run**: `make run` (reads `.env`; the API listens on `PORT`)
- **Build**: `go build ./...`
- **Check**: `go vet ./...` and `go test -race ./...`
- **Format**: `gofmt -l <files you changed>` (a few older files are not gofmt-clean; leave them)
- **Migrations**: `make migrate-up` with `DATABASE_URL` set (golang-migrate, files in `migrations/`). The deploy workflow runs `migrate up` against production before each Cloud Run deploy.

## Local database
The dev database is the `boundary_bytes_pg` Podman container on port 5432 (`podman start boundary_bytes_pg`). It is loaded by `../boundary-bytes-parser`.

## Chase 300 (`internal/service/chase`)
- The game runs entirely in the API: squads, picks, the simulated chase and the leaderboard. Runs are stored in `chase_run` and hold nothing about the player.
- Playable leagues and their `Pace` are in `settings.go`. After changing the engine, a constant or the league list, re-tune with `go run ./cmd/chase-calibrate` (read-only, takes a few minutes) and copy the paces it prints.
