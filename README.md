# voidgrid-management

One app for a Docker homelab: stack management, backup and secrets as features, switched on in settings. The
design is in [DESIGN.md](DESIGN.md). Nothing beyond a healthcheck is built yet.

I wrote this using Claude. I am not a Go developer and I have not read all of it. It is a one person plus AI
project built for my own homelab, so you probably shouldn't use it. If you do anyway, read the code before
trusting it.

## Development

Everything runs in Docker, so no Go toolchain is needed on the host:

- `scripts/build.sh`: build `bin/voidgrid-management`
- `scripts/test.sh`: `go test -race ./...`
- `scripts/vet.sh`, `scripts/fmt.sh`, `scripts/lint.sh`, `scripts/lint-md.sh`
- `pre-commit install`: gitleaks on commit and push, the linters on commit

Images are built only by GitHub Actions on `v*` tags and pushed to `ghcr.io/voidgrid/voidgrid-management`. A tag
with a hyphen (`v0.1.0-rc1`) pushes `:<tag>` and `:beta`. A tag without one pushes `:<tag>`, `:latest` and `:beta`.

## License

MIT, see [LICENSE](LICENSE).
