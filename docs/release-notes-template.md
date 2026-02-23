# ProxyAtlas Release Notes Template

## Highlights

- Summarize major improvements in this release.
- Mention performance/quality gains users will notice.

## Breaking Changes

- List CLI/API behavior changes, if any.
- If none: `None`.

## Checksums

- Include a short integrity verification guide:
  - `sha256sum -c checksums.txt`
  - PowerShell equivalent from `docs/release-checklist.md`

## Supported Platforms

- `darwin-amd64`
- `darwin-arm64`
- `linux-amd64`
- `linux-arm64`
- `windows-amd64`
- `windows-arm64`

## Known Limitations

- Free proxies are unstable and often short-lived.
- Strict mode can return zero healthy proxies in some windows.

## Upgrade Notes

- Note migration actions, config changes, and recommended flags.
- If none: `No migration required`.
