---
status: accepted
---

# Dashboard Packaging, Zero-Node Embedded UI, and Container Volume Ownership

We package the private maintainer dashboard as a **dedicated `cmd/agent-factory-dashboard` binary** inside the existing Go module, embed its frontend via `//go:embed` as **zero-Node modular vanilla ES modules and CSS** (served with startup-computed `ETag` + `Cache-Control: no-cache` and strict CSP), and ship multi-arch container images on a minimal **`alpine` + `su-exec` non-root privilege-drop** runtime alongside cross-platform standalone binaries on `v*` releases. Snack Pack Games deploys the version-pinned public GHCR image from a separate private ops repository (`snackpackgames/agent-factory-ops`) using Fly.io's native `[[files]]` config mount.

## Considered Options

- **Subcommand (`agent-factory dashboard serve`) inside `cmd/agent-factory`:** Rejected because `action.yml` compiles `./cmd/agent-factory` from source on every adopter CI run; bundling the HTTP server, collector, auth layer, and embedded UI assets into the CLI would inflate CI build time and CLI release binaries (or force build-tag fragmentation across contributors and CI).
- **TypeScript + Vite SPA in `web/` (with multi-stage Docker and checked-in `dist/` or build tags):** Rejected because the validated UI (compact operational tables, filter pills, expandable diagnostics, and a slide-over `On-Demand Diagnostic` drawer consuming typed `/api/v1/*` DTOs) does not justify adding Node.js/npm/lockfile maintenance, Dependabot churn, or checked-in-bundle merge conflicts to a Go-only cross-OS CI repository.
- **Server-rendered Go `html/template` + progressive enhancement:** Rejected because it duplicates rendering logic for interactive client-side state (window toggles, `Idle Skipped` filtering, expandable timeline diagnostics, `inspect` drawer, and post-v1 `Safe Action` confirmation modals) alongside the `/api/v1/*` JSON API.
- **`gcr.io/distroless/static-debian12:nonroot` runtime stage:** Rejected because Fly.io mounts freshly provisioned persistent volumes as `root:root` with no `uid`/`gid` mount option, causing `EACCES` on `DATA_DIR` under shell-less distroless images unless operators manually pre-`chown` volumes or run the server as root.
- **Custom wrapper `Dockerfile` in the private ops repo or rolling `:main` GHCR tags:** Rejected because Fly.io `[[files]]` cleanly mounts the private `Dashboard Registry` (`dashboard.yaml`) onto the version-pinned public GHCR image without a second container build, and tying GHCR tags strictly to `v*` releases prevents unreviewed commits from mutating deployed tags.

## Consequences

- `cmd/agent-factory` remains a fast, lean CLI for `action.yml` and local workflows while `cmd/agent-factory-dashboard` (`serve`, `validate [--check-env]`, `version`) shares `internal/config`, `internal/gemini`, and `observability/v1` types with zero extra `go.mod` dependencies.
- `go build ./...`, `go test -race ./...`, and Docker builds remain 100% Go-only across Linux, macOS, and Windows; Go tests verify embedded asset integrity and zero inline scripts/styles under strict CSP (`default-src 'self'; script-src 'self'; style-src 'self'`), while `--ui-dir` provides instant local browser refresh during UI development without recompiling Go.
- Serving `/assets/*` with a startup-computed `ETag` and `Cache-Control: no-cache` guarantees cheap `304 Not Modified` revalidation without stale transitive ES module (`import './...js'`) graphs across deploys.
- The root `Dockerfile` runs a ~10-line entrypoint that fixes `DATA_DIR` ownership only when started as root and immediately drops privileges via `exec su-exec 65532:65532` (skipping `chown`/`su-exec` when invoked via `--user`), ensuring fresh Fly.io volumes and Docker Compose mounts work out of the box while the Go server never runs as root.
- Public `agent-factory` stays free of private repository names, maintainer emails, and secrets (shipping only generic templates under `examples/dashboard/` and `docs/dashboard-self-hosting.md`), while Snack Pack Games manages its live `fly.toml`, `dashboard.yaml`, and `fly secrets` in `snackpackgames/agent-factory-ops` with manual pinned-tag `fly deploy`.
