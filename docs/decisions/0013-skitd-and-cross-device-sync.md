# 0013 · `skitd` and opt-in cross-device sync

Date: 2026-12-06. Status: accepted.

**Context.** Tenet 1 says we never lose a session; Tenet 2 says everything stays on the user's machine by default,
naming one planned exception: _"a sync service that aggregates sessions across a user's own devices is planned as a
supported, opt-in integration the user runs or chooses."_

In practice Juan works across two personal MacBooks on his home network (`mbp-1` M4 Max and `air` M3, with a closet Mac
mini `joseph` joining later; his work MacBook lives on an isolated VLAN and never connects), alongside a closet cluster
of Raspberry Pi 5 nodes (`jojo-1/2/3`, with Caddy serving `*.jojos.local` under a trusted `mkcert` house CA on `jojo-3`,
backed up nightly to `jojo-2` and off-site to encrypted cloud storage). Without sync:

1. A laptop failure or lost disk loses sessions that only lived in its `~/.sessionkit`.
2. Projects started in the office (`mbp-1`) and continued in the bedroom (`air`) split their session history across two
   disconnected archives.
3. Pulling everything blindly onto every laptop forever could grow heavier than wanted, while pushing everything to a 2
   TB NVMe node in the closet costs almost nothing (~1–3 GB/year compressed).

**Decision.**

1. **`skitd` is a self-hosted vault daemon (`cmd/skitd`), built from the same Go engine (`sessionkit/archive`,
   `sessionkit/store`, `sessionkit/sync`).** It runs on `jojo-3` (`linux/arm64`, zero CGO) behind Caddy at
   `https://skit.jojos.local` and stores a standard `skit` home directory (`/data` -> `/opt/stacks/skit/data`), so its
   on-disk files are plain `.jsonl.zst` archives, companions, `annotations.json`, and `skit.sqlite` — directly
   inspectable and directly backed up by `jojo-2`'s nightly pull script and off-site encrypted cloud backup.
2. **Sync is opt-in and asymmetric by default.** Until `skit sync setup <url>` is run (writing `<home>/sync.json`),
   `skit` makes zero network calls. When enabled:
   - **Push (`Mac -> skitd`):** Pushes **100%** of non-forgotten archived sessions incrementally (`ArchiveSHA256`
     manifest diff), including companions, human annotations, `forgotten.json` tombstones, and content-addressed
     `sha256 -> fp16[768]` vector rows.
   - **Pull (`skitd -> Mac`):** Auto-pulls sessions active within a configurable window (`pull_days: 90` by default; `0`
     for push-only backup, `-1` for full mirror). Older sessions vaulted on `skitd` are listed in a lightweight remote
     catalog (`remote-catalog.json`) and can be pulled onto a MacBook on demand (`skit sync pull <id>` or one click in
     `SessionVisualizer`).
3. **Merges obey ADR 0008 (the archive never shrinks).** `ImportBundle` verifies zstd integrity and SHA-256 before
   writing. A copy with fewer decoded records never replaces a fuller copy (the thinner copy is kept beside it as
   `<copy>.prev-<host>-<UTC>`). Divergent histories keep the earlier branch as `.prev-*`. Annotations merge additively
   (tag union + LWW per note key by `updated_at`). `forgotten.json` tombstones propagate explicit `skit forget` purges
   across synced personal devices.
4. **Vectors ride along by content hash.** Because `vectors` rows are keyed by `sha256(chunk text)[:16]` +
   `vector_source`, embeddings computed on one Apple Silicon MacBook transfer directly in the bundle: neither the second
   MacBook nor the Raspberry Pi needs to re-embed synced sessions.
5. **Authentication and mobile web access.** Every `/sync/v0/*` API call requires `Authorization: Bearer <token>`
   (256-bit secret in `SKITD_TOKEN` on `skitd`; stored in macOS Keychain under service `skit-sync` on Macs, never in
   `sync.json`). Visiting `https://skit.jojos.local/` in a browser (e.g. Safari on iPhone over UniFi Teleport) presents
   a token sign-in gate that sets an `HttpOnly; SameSite=Strict` HMAC cookie and serves a read-only responsive vault UI
   for browsing and searching archived sessions across machines.

**Consequences.** Default local-only behaviour is unchanged when `sync.json` is absent or `enabled: false`. When away
from the home network (and Teleport is off), background sync inside `skit serve` times out cleanly in 5 seconds, records
`reachable: false`, and catches up automatically on the next home poll.
