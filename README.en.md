# BeeCount-Cloud-Go

[中文](README.md) · [Linux installation](deploy/README.md) · [Backups](BACKUP.md) · [API coverage](COVERAGE.md) · [Contributing](CONTRIBUTING.md)

BeeCount-Cloud-Go is an independent server for BeeCount clients. Each household member signs in with a separate account and joins shared ledgers by invitation. One Go executable handles HTTP, WebSocket notifications, encrypted backups and restores. SQLite stores transactions, membership, synchronization history and attachments.

You can run the service without Docker, Python or a separate database. You manage the host, TLS certificates and backups.

## Is it a fit?

| Use case | What to expect |
|---|---|
| Shared ledgers | Roles, transactions, budgets, attachments, incremental sync and catch-up after reconnecting. Clients decide when to upload. Notifications can be coalesced. |
| Existing data | The server opens its own SQLite format. Never point it at a phone database, a Python server database or a Workers export. |
| Administration | Management APIs are included. The official web frontend is a separate project. |
| Integrations | Personal access tokens for MCP and CSV imports. AI and document search are off by default. External currency quotes are on by default and can be disabled. |
| Hosting | One process on local storage, using SQLite WAL. Do not run multiple instances against the same file. |

Tests against a [pinned Python server](https://github.com/TNT-Likely/BeeCount-Cloud/tree/390e2b91786e14d6624f938cce2bb98b41bbcab7) observed successful calls on both sides for 147 HTTP operations. For 70 operations the tests also saw a matching client error other than 401. This does not guarantee identical fields, permissions or failure behavior. See [mobile compatibility](IOS.md), [AI](AI_PARITY.md) and [MCP](MCP_REVIEW.md).

## Download a binary

Get the archive for Linux or macOS (amd64 or arm64) and `SHA256SUMS` from the [latest release](https://github.com/JettHu/BeeCount-Cloud-Go/releases/latest). Follow the [verification example](RELEASE.md). Linux builds statically link musl and SQLite. The systemd installer is Linux-only. macOS builds are not Developer ID signed or notarized.

To try the binary locally, skip the build command below and replace `./trial` with `./beecount-go`.

## Try it locally

Use Bash on Linux or macOS with Go 1.27.5, a C compiler and OpenSSL. Run this in the source directory. It creates a private temporary directory and disables registration and outbound exchange rate requests. Keep the printed path if you want to inspect the database or remove the trial files later.

```bash
set -eu
umask 077
CGO_ENABLED=1 go build -trimpath -o trial .
export DATA_DIR="$(mktemp -d)"
export CREDENTIALS_DIRECTORY="$DATA_DIR/credentials"
mkdir "$CREDENTIALS_DIRECTORY"
openssl rand -hex 48 > "$CREDENTIALS_DIRECTORY/jwt"
echo "$DATA_DIR"
read -r -s -p "Admin password (12+ characters recommended) > " pass
echo
printf '%s' "$pass" | ./trial init-admin "$DATA_DIR" admin@example.org
unset pass
PORT=18080 BC_ALLOW_REGISTRATION=0 EXCHANGE_RATE_PROXY_ENABLED=false ./trial serve
```

In a second terminal run `curl -fsS http://127.0.0.1:18080/ready`. A 200 response confirms database readiness. Stop the server with Ctrl+C. The OS may remove temporary files. Use persistent storage for real ledgers.

## Connect a household

1. Build on a compatible Linux host with systemd 252 or later. Run `sudo ./trial install v1` on a clean host. The installer creates a dedicated user and credentials. It leaves services and timers stopped. See the [deployment guide](deploy/README.md) for initial admin setup, upgrades and rollback.
2. Create separate accounts using a compatible admin frontend or temporary registration on an isolated loopback listener. Close registration before allowing external traffic. Use a trusted HTTPS endpoint. Preserve `/api/v1/` and WebSocket upgrades on `/ws` when proxying.
3. Back up any local phone data. In the iOS or Android client, choose a self-hosted BeeCount Cloud server and enter the server root, for example `https://ledger.example.org`. Menu names may vary. The loopback address on a phone points to the phone itself.
4. Invite a second account into a test ledger. Check the amount and author of a new entry on both devices, including after a disconnect.

## Operations

- Generate an age key on a recovery device and give the server only its public recipient. Use `backup create` for encrypted online snapshots. Remote copies use rclone. Verify a restore into an empty directory before enabling the timer. Keep the original JWT secret separately, especially with TOTP. See [backup commands](BACKUP.md).
- A five-minute synthetic Linux x86_64 run with 1,200 writes and 2,521 reads used 4.21 CPU seconds and peaked at 28.54 MiB sampled RSS. These figures exclude WAN traffic, attachment uploads, backups and AI. [Reproduce the workload](BENCHMARK.md) before sizing a host.
- Check `/ready`, certificate trust and WebSocket forwarding if a device cannot sync. See [concurrency and restore limits](OPERATIONS.md) for temporary storage requirements and 503 responses.

## License and reporting

Original code is licensed under [AGPL-3.0-only](LICENSE). Third-party terms remain in effect. See [provenance](RELEASE_REVIEW.md), [security reporting](SECURITY.md), [developer reference](REFERENCE.md) and [release packaging](RELEASE.md).
