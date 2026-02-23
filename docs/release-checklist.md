# ProxyAtlas Release Checklist

## Pre-release

1. Run `go mod tidy`.
2. Run `go vet ./...`.
3. Run `go test ./...`.
4. (Linux CI) ensure race test is green.
5. Run local smoke:
   - `go run ./cmd/proxyharvest ...`
   - `go run ./cmd/proxycheck ...`
6. Confirm outputs are produced:
   - `data/harvest/latest.jsonl`
   - `data/check/latest.jsonl`
   - `data/check/report.json`

## Git publish

1. `git init -b main` (first time only).
2. `git remote add origin git@github.com:Mohammadrce/ProxyAtlas.git` (first time only).
3. `git add .`
4. `git commit -m "release: v0.1.0 proxyatlas hardening"`
5. `git push -u origin main`

## Tag release

1. `git tag v0.1.0`
2. `git push origin v0.1.0`
3. Verify GitHub Actions:
   - CI workflow successful
   - Release workflow published artifacts and checksums

## Post-release

1. Check scheduled updater workflow status.
2. Validate latest artifacts include:
   - harvest JSONL/TXT/report
   - check JSONL/TXT/report
3. Update changelog for next iteration.
