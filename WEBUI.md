# sing-box Embedded Web GUI (`sb-webui`)

This branch adds a self-contained **Web GUI** directly into the `sing-box` binary so you can add, edit, import, test, save, and switch proxy nodes from any browser on your LAN—designed specifically for Ubuntu side-route (gateway) deployments.

All Web GUI code lives in `experimental/webui/`, `cmd/sing-box/cmd_webui.go`, and `scripts/deploy-webui.sh`, leaving upstream `SagerNet/sing-box` files untouched for clean future rebases/merges.

---

## One-Click Deployment on Ubuntu

Run this single command on your Ubuntu side-route server to build and deploy both the `sing-box` core (with all protocol build tags enabled) and the Web GUI as a `systemd` service:

```bash
curl -fsSL https://raw.githubusercontent.com/matteverett1102/sing-box/sb-webui/scripts/deploy-webui.sh | sudo bash
```

Optional flags (for example, setting a Web GUI password or custom port/config path):

```bash
curl -fsSL https://raw.githubusercontent.com/matteverett1102/sing-box/sb-webui/scripts/deploy-webui.sh | sudo bash -s -- \
  --port 9091 \
  --config /etc/sing-box/config.json \
  --secret "your-strong-password"
```

What the script does:
1. Installs build tools and the exact Go toolchain required by `go.mod`.
2. Clones/updates the `sb-webui` branch and compiles `sing-box` with all protocol tags (`release/DEFAULT_BUILD_TAGS_OTHERS`).
3. Enables Linux IPv4/IPv6 forwarding (`/etc/sysctl.d/99-sing-box-gateway.conf`) for side-route gateway traffic.
4. Preserves your existing `/etc/sing-box/config.json` (creating a backup first), or generates a ready-to-use TUN gateway starter config if none exists.
5. Installs and starts `sing-box-webui.service`, serving the Web GUI at `http://<ubuntu-lan-ip>:9091`.

To uninstall later (preserves `config.json`):
```bash
curl -fsSL https://raw.githubusercontent.com/matteverett1102/sing-box/sb-webui/scripts/deploy-webui.sh | sudo bash -s -- --uninstall
```

---

## Manual CLI Usage

```bash
sing-box webui -c /etc/sing-box/config.json -l 0.0.0.0:9091
```

| Flag | Default | Description |
|------|---------|-------------|
| `-c, --config` | `config.json` | Path to your sing-box configuration file |
| `-l, --listen` | `0.0.0.0:9091` | HTTP address and port for the Web GUI |
| `--secret` | *(empty)* | Optional password/token (or set `SING_BOX_WEBUI_SECRET`) |
| `--selector` | *(auto)* | Primary `selector` outbound tag (auto-detects first selector if omitted) |
| `--no-core` | `false` | Serve Web GUI only without running the embedded sing-box core |

---

## Features

* **All sing-box protocols supported:** Ready-to-edit templates for every outbound and endpoint protocol (`vless`, `vmess`, `trojan`, `shadowsocks`, `hysteria2`, `hysteria`, `tuic`, `anytls`, `shadowtls`, `naive`, `snell`, `socks`, `http`, `ssh`, `tor`, `wireguard`, `tailscale`, `masque-client`, `openvpn-client`, `openconnect`, `ikev2-client`, `sstp-client`, `selector`, `urltest`, `direct`, `block`), plus full raw JSON validation via sing-box's own parser.
* **Share-link & subscription import:** Paste `vless://`, `vmess://`, `trojan://`, `ss://`, `hysteria2://`, `tuic://`, `anytls://`, `socks://`, `http://` links, Base64 payloads, or fetch a remote subscription URL.
* **Instant node switching:** Switches the active node live in memory and persists `default` in `config.json`.
* **Gateway safety:** Validates every edit with `sing-box` before saving, backs up `config.json.bak`, and automatically rolls back if a reload fails.
* **Latency testing & live logs:** Test single or all nodes and inspect real-time logs from your browser.

---

## Syncing Upstream `SagerNet/sing-box` Updates

Because `testing` is left untouched and no upstream files are modified:

```bash
git fetch upstream
git checkout testing && git merge upstream/testing
git checkout sb-webui && git rebase testing
```
