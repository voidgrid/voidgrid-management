# voidgrid-management

One app for a Docker homelab: stack management, backup and secrets as features, switched on in settings. The
design is in [DESIGN.md](DESIGN.md). So far it has the API skeleton and first-run setup; the rest is design.

I wrote this using Claude. I am not a Go developer and I have not read all of it. It is a one person plus AI
project built for my own homelab, so you probably shouldn't use it. If you do anyway, read the code before
trusting it.

## Running it

[deploy/docker-compose.example.yml](deploy/docker-compose.example.yml) is an example deployment. Before the first
start, create the root key once with `keygen`. It encrypts the account's TOTP seed and the OIDC client secret, and the
compose file mounts it as a Docker secret at `/run/secrets/vgm-root-key`.

On first start the log prints a one-time setup token. Use it with the setup API (the `/docs` page lists the
operations) to create the one account with a password and TOTP, or to configure OIDC. Sign-in and setup are refused
over plain HTTP unless the request comes through an HTTPS proxy or from a network listed in `VGM_HTTP_ALLOWED_NETS`.

Settings, all environment variables:

- `VGM_LISTEN_ADDR`: where the server listens (default `127.0.0.1:8800`, `0.0.0.0:8800` in the image)
- `VGM_DB_PATH`: the SQLite file (default `/data/management.db`)
- `VGM_ROOT_KEY_PATH`: the root key file (default `/run/secrets/vgm-root-key`)
- `VGM_HTTP_ALLOWED_NETS`: comma-separated CIDRs allowed to sign in over plain HTTP (default none)
- `VGM_STACK_DIRS`: comma-separated host directories the stacks live in (default none, so no stack is listed)
- `VGM_DOCKER_SOCKET`: the Docker Engine socket (default `/var/run/docker.sock`)

`GET /api/v1/stacks` lists the running and stopped compose stacks in those directories, read from Docker's labels. It
reads no files and changes nothing. A stack that is fully `down` has no containers, so it is not listed. The server
needs the Docker socket and the socket's group. Access to the socket is root on the host.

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
