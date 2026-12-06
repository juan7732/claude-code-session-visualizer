# Self-Hosting `skitd`: Cross-Device Vault and Multi-Machine `Now`

SessionVisualizer and `skit` are local-first: nothing leaves your Mac unless you configure a self-hosted **`skitd`**
server of your own ([ADR 0013](decisions/0013-skitd-and-cross-device-sync.md)).

Running `skitd` on a Raspberry Pi, home server, NAS, or private VM gives you three things:

1. **A secondary vault of every session across your Macs** — raw `.jsonl.zst` transcripts, subagents, spilled tool
   outputs, Antigravity deliverables, human annotations, `forgotten.json` tombstones, and content-addressed `fp16[768]`
   meaning-search vectors (so a second Mac never has to re-embed text the first Mac already embedded).
2. **Asymmetric rolling sync (`--pull-days`)** — every connected Mac pushes **100%** of its non-forgotten archives to
   `skitd`, while auto-pulling only a rolling window of recent sessions (default **90 days**) so laptops stay lean and
   older sessions remain one click or command away (`skit sync pull <id>` or `skit sync pull --all`).
3. **A token-protected web UI (`Vault` + live multi-machine `Now`)** — reachable from a phone or browser over your LAN
   or VPN (Tailscale, WireGuard, UniFi Teleport) with live 1-second prompt-cache countdowns and active tool status
   across all of your machines.

---

## 1. Build the Container Image

`cmd/skitd/Dockerfile` builds a static Go binary into a minimal rootless `alpine:3.21` image (`USER 1000:1000`,
`/healthz` healthcheck) for `linux/arm64` (Raspberry Pi 5 / Apple silicon VM) or `linux/amd64`.

```sh
# Build locally for Raspberry Pi 5 / ARM64:
just skitd-image image=skitd tag=latest

# Or build and push to your own container registry (GHCR, Forgejo, Docker Hub, etc.):
just skitd-push image=registry.example.internal/you/skitd tag=0.6.1
```

You can also compile `skitd` directly without Docker:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o skitd ./cmd/skitd
```

---

## 2. Run `skitd` with Docker Compose

Create a directory on your server with mode `0700` owned by UID/GID `1000:1000` and generate a random 256-bit Bearer
token:

```sh
umask 077
mkdir -p /opt/stacks/skit/data
chown 1000:1000 /opt/stacks/skit/data
printf "SKITD_TOKEN=%s\n" "$(openssl rand -hex 32)" > /opt/stacks/skit/.env
```

`compose.yaml`:

```yaml
services:
  skitd:
    image: registry.example.internal/you/skitd:0.6.1
    container_name: skitd
    user: "1000:1000"
    restart: unless-stopped
    env_file:
      - .env
    command: ["--listen", "0.0.0.0:8480", "--home", "/data", "--device", "vault"]
    volumes:
      - /opt/stacks/skit/data:/data
      - /etc/localtime:/etc/localtime:ro
```

Start it and check `/healthz` (the only unauthenticated route):

```sh
docker compose up -d
curl -fsS http://127.0.0.1:8480/healthz
# {"device":"vault","sessions":0,"status":"ok","version":"v0.6.1"}
```

### Put TLS in Front of `skitd`

Always serve `skitd` over HTTPS (for example behind Caddy with an internal `mkcert` CA, Tailscale HTTPS certs, or Let's
Encrypt) so your Bearer token is never sent in cleartext:

```caddyfile
skit.example.internal {
    reverse_proxy skitd:8480
}
```

If you use a private CA (such as `mkcert`), install the root CA into the system trust store on each Mac and phone
(`mkcert -install`), or point `SKIT_SYNC_CA_FILE` at the PEM certificate if needed.

---

## 3. Connect Your Macs

On each Mac you want to sync (for example `mbp` and `air`), store the token in macOS Keychain and configure
`~/.sessionkit/sync.json`:

```sh
# Pipe the token over SSH so it never prints in your terminal history:
ssh your-server 'sed -n "s/^SKITD_TOKEN=//p" /opt/stacks/skit/.env' | \
  skit sync setup https://skit.example.internal --device mbp --pull-days 90 --token-stdin

# Run the first sync right away:
skit sync run
```

Or configure it in the Mac app under **Settings (`⌘,`) › Sync**.

Once enabled, the background `skit serve` agent automatically:

- Runs an incremental archive/vector/annotation/tombstone sync every **3 minutes** (quietly skipping with a fast timeout
  when you are away from your home network or VPN).
- Pushes lightweight live **`Now`** snapshots (`PUT /sync/v0/now`) immediately when a session's state, active tool, or
  focus changes (every 15 seconds while a session is running or has a warm prompt cache, and every 60 seconds when
  idle). If a laptop closes its lid (`>2 minutes` without a heartbeat), `skitd` marks its running processes closed while
  continuing to count down server-side prompt-cache expirations accurately.

### Useful Sync Commands

```sh
skit sync status             # configured URL, device name, last sync result, older server-only count
skit sync run                # push all local archives + pull recent window now
skit sync pull <id-prefix>   # pull a specific older archived session on demand
skit sync pull --all         # pull every session vaulted on skitd regardless of age
skit sync disable            # stop syncing (keeps local archives intact)
```

---

## 4. Mobile & Browser Access (`Now` + `Vault`)

Open `https://skit.example.internal` in Safari or any browser on your LAN or VPN and sign in once with your
`SKITD_TOKEN` (stored in an `HttpOnly; SameSite=Strict` HMAC cookie for 90 days).

- **`Now` (`#now`):** Live cards across all reporting Macs with 1-second elapsed timers, warm prompt-cache progress
  bars, per-machine online/offline chips, harness/machine/window (`1h` / `4h` / `24h`) filters, and a **Transcript →**
  button whenever the session already has a vaulted copy.
- **`Vault`:** Full-text search, session summaries, chapters, Antigravity deliverables, and transcripts across every
  machine, filterable by harness (`Claude` / `Antigravity`) and origin machine.

To copy the token from a configured Mac's Keychain straight to your clipboard (or Universal Clipboard to paste on an
iPhone) without printing it:

```sh
security find-generic-password -s skit-sync -a skit.example.internal -w | pbcopy
```

---

## 5. Backing Up `skitd`

Everything `skitd` holds lives under `/data` (`skit.sqlite`, `archive/`, `annotations.json`, `forgotten.json`,
`now-devices.json`). For a clean point-in-time backup to another disk or off-site `restic` repository, stop `skitd`
briefly (`docker stop skitd`), archive `/opt/stacks/skit/data`, and start `skitd` again (`docker start skitd`) —
typically 1–3 seconds of downtime.
