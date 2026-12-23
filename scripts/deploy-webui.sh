#!/usr/bin/env bash
set -euo pipefail

# One-click Ubuntu deployment script for sing-box core + embedded Web GUI (sb-webui branch).
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/matteverett1102/sing-box/sb-webui/scripts/deploy-webui.sh | sudo bash
#   curl -fsSL https://raw.githubusercontent.com/matteverett1102/sing-box/sb-webui/scripts/deploy-webui.sh | sudo bash -s -- --port 9091 --secret "my-password"

REPO_URL="${REPO_URL:-https://github.com/matteverett1102/sing-box.git}"
BRANCH="${BRANCH:-sb-webui}"
INSTALL_BIN="/usr/local/bin/sing-box"
SRC_DIR="${SRC_DIR:-/opt/sing-box-src}"
CONFIG_PATH="${CONFIG_PATH:-/etc/sing-box/config.json}"
WEBUI_LISTEN="${WEBUI_LISTEN:-0.0.0.0:9091}"
WEBUI_SECRET="${WEBUI_SECRET:-}"
WEBUI_SELECTOR="${WEBUI_SELECTOR:-}"
ENABLE_GATEWAY="${ENABLE_GATEWAY:-1}"
SERVICE_NAME="sing-box-webui"
UNINSTALL=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port)
      WEBUI_LISTEN="0.0.0.0:$2"
      shift 2
      ;;
    --listen)
      WEBUI_LISTEN="$2"
      shift 2
      ;;
    --config)
      CONFIG_PATH="$2"
      shift 2
      ;;
    --secret)
      WEBUI_SECRET="$2"
      shift 2
      ;;
    --selector)
      WEBUI_SELECTOR="$2"
      shift 2
      ;;
    --branch)
      BRANCH="$2"
      shift 2
      ;;
    --no-gateway-sysctl)
      ENABLE_GATEWAY=0
      shift
      ;;
    --uninstall)
      UNINSTALL=1
      shift
      ;;
    -h|--help)
      cat <<EOF
Usage: sudo $0 [options]
  --port <port>          Web GUI port (default: 9091, binds 0.0.0.0:<port>)
  --listen <addr:port>   Full Web GUI listen address (default: 0.0.0.0:9091)
  --config <path>        Path to sing-box config.json (default: /etc/sing-box/config.json)
  --secret <password>    Optional Web GUI password/token
  --selector <tag>       Primary selector outbound tag (auto-detected if omitted)
  --branch <branch>      Git branch to build (default: sb-webui)
  --no-gateway-sysctl    Skip enabling net.ipv4.ip_forward / net.ipv6.conf.all.forwarding
  --uninstall            Stop and remove the systemd service and binary (keeps config.json)
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if [[ "${EUID}" -ne 0 ]]; then
  echo "Please run as root (e.g. with sudo)." >&2
  exit 1
fi

log() { echo -e "\033[1;34m[sing-box-webui]\033[0m $*"; }

if [[ "${UNINSTALL}" -eq 1 ]]; then
  log "Stopping and removing ${SERVICE_NAME}.service..."
  systemctl disable --now "${SERVICE_NAME}.service" 2>/dev/null || true
  rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
  systemctl daemon-reload
  rm -f "${INSTALL_BIN}"
  log "Uninstalled. Your configuration at ${CONFIG_PATH} was preserved."
  exit 0
fi

log "Installing system build prerequisites..."
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq git curl ca-certificates tar build-essential >/dev/null

# Determine architecture for Go tarball
ARCH="$(dpkg --print-architecture)"
case "${ARCH}" in
  amd64|arm64) GO_ARCH="${ARCH}" ;;
  *) echo "Unsupported architecture: ${ARCH}" >&2; exit 1 ;;
esac

# Clone or update source repository
if [[ -f "./go.mod" && -f "./cmd/sing-box/cmd_webui.go" ]]; then
  BUILD_DIR="$(pwd)"
  log "Using current local checkout at ${BUILD_DIR}"
else
  BUILD_DIR="${SRC_DIR}"
  if [[ -d "${BUILD_DIR}/.git" ]]; then
    log "Updating repository in ${BUILD_DIR} (branch: ${BRANCH})..."
    git -C "${BUILD_DIR}" fetch origin "${BRANCH}" --depth=1
    git -C "${BUILD_DIR}" checkout -B "${BRANCH}" "origin/${BRANCH}"
  else
    log "Cloning ${REPO_URL} (branch: ${BRANCH}) into ${BUILD_DIR}..."
    rm -rf "${BUILD_DIR}"
    git clone --depth=1 --branch "${BRANCH}" "${REPO_URL}" "${BUILD_DIR}"
  fi
fi

# Ensure Go matches the version required by go.mod
REQ_GO_VER="$(awk '/^go /{print $2; exit}' "${BUILD_DIR}/go.mod")"
CUR_GO_VER=""
if command -v go >/dev/null 2>&1; then
  CUR_GO_VER="$(go version | awk '{print $3}' | sed 's/^go//')"
fi

if [[ -z "${CUR_GO_VER}" ]] || [[ "$(printf '%s\n%s\n' "${REQ_GO_VER}" "${CUR_GO_VER}" | sort -V | head -n1)" != "${REQ_GO_VER}" ]]; then
  log "Installing Go ${REQ_GO_VER} (${GO_ARCH})..."
  TMP_GO="/tmp/go${REQ_GO_VER}.linux-${GO_ARCH}.tar.gz"
  curl -fsSL "https://go.dev/dl/go${REQ_GO_VER}.linux-${GO_ARCH}.tar.gz" -o "${TMP_GO}"
  rm -rf /usr/local/go
  tar -C /usr/local -xzf "${TMP_GO}"
  rm -f "${TMP_GO}"
  export PATH="/usr/local/go/bin:${PATH}"
fi
export PATH="/usr/local/go/bin:${PATH}"
log "Using $(go version)"

# Build sing-box with ALL default protocol build tags
TAGS="$(tr -d '\r\n' < "${BUILD_DIR}/release/DEFAULT_BUILD_TAGS_OTHERS")"
LDFLAGS_SHARED="$(tr -d '\r\n' < "${BUILD_DIR}/release/LDFLAGS")"
VERSION="$(git -C "${BUILD_DIR}" describe --tags --always 2>/dev/null || echo "sb-webui")"

log "Building sing-box (${VERSION}) with all protocol tags..."
log "Build tags: ${TAGS}"
(
  cd "${BUILD_DIR}"
  CGO_ENABLED=0 go build \
    -trimpath \
    -tags "${TAGS}" \
    -ldflags "-X 'github.com/sagernet/sing-box/constant.Version=${VERSION}' ${LDFLAGS_SHARED} -s -w -buildid=" \
    -o "${INSTALL_BIN}.new" \
    ./cmd/sing-box
)
chmod 0755 "${INSTALL_BIN}.new"
mv "${INSTALL_BIN}.new" "${INSTALL_BIN}"
log "Installed binary to ${INSTALL_BIN}"

# Enable IP forwarding for Ubuntu side-route gateway operation
if [[ "${ENABLE_GATEWAY}" -eq 1 ]]; then
  log "Enabling Linux IP forwarding for side-route gateway..."
  cat > /etc/sysctl.d/99-sing-box-gateway.conf <<EOF
net.ipv4.ip_forward = 1
net.ipv6.conf.all.forwarding = 1
EOF
  sysctl --system >/dev/null 2>&1 || true
fi

# Preserve existing config.json, or create a side-route gateway starter config if missing
CONFIG_DIR="$(dirname "${CONFIG_PATH}")"
mkdir -p "${CONFIG_DIR}" /var/lib/sing-box
if [[ -f "${CONFIG_PATH}" ]]; then
  cp "${CONFIG_PATH}" "${CONFIG_PATH}.pre-webui.bak"
  log "Preserved existing configuration at ${CONFIG_PATH} (backup: ${CONFIG_PATH}.pre-webui.bak)"
else
  log "No existing config found; creating Ubuntu side-route gateway starter config at ${CONFIG_PATH}..."
  cat > "${CONFIG_PATH}" <<'EOF'
{
  "log": {
    "level": "info",
    "timestamp": true
  },
  "dns": {
    "servers": [
      {
        "tag": "remote-dns",
        "type": "https",
        "server": "1.1.1.1",
        "detour": "proxy"
      },
      {
        "tag": "local-dns",
        "type": "udp",
        "server": "223.5.5.5"
      }
    ],
    "final": "remote-dns"
  },
  "inbounds": [
    {
      "type": "tun",
      "tag": "tun-in",
      "interface_name": "tun0",
      "address": [
        "172.19.0.1/30"
      ],
      "auto_route": true,
      "auto_redirect": true,
      "strict_route": true
    },
    {
      "type": "mixed",
      "tag": "mixed-in",
      "listen": "0.0.0.0",
      "listen_port": 7890
    }
  ],
  "outbounds": [
    {
      "type": "selector",
      "tag": "proxy",
      "outbounds": [
        "direct"
      ],
      "default": "direct"
    },
    {
      "type": "direct",
      "tag": "direct"
    }
  ],
  "route": {
    "rules": [
      {
        "action": "sniff"
      },
      {
        "protocol": "dns",
        "action": "hijack-dns"
      },
      {
        "ip_is_private": true,
        "outbound": "direct"
      }
    ],
    "final": "proxy",
    "auto_detect_interface": true,
    "default_domain_resolver": "local-dns"
  },
  "experimental": {
    "cache_file": {
      "enabled": true,
      "path": "/var/lib/sing-box/cache.db"
    }
  }
}
EOF
fi

# Stop any conflicting legacy sing-box.service before starting sing-box-webui.service
if systemctl is-active --quiet sing-box.service 2>/dev/null; then
  log "Stopping legacy sing-box.service to avoid TUN/port conflicts..."
  systemctl stop sing-box.service || true
  systemctl disable sing-box.service || true
fi

# Build ExecStart arguments
EXEC_ARGS="webui -D /var/lib/sing-box -c ${CONFIG_PATH} -l ${WEBUI_LISTEN}"
if [[ -n "${WEBUI_SELECTOR}" ]]; then
  EXEC_ARGS="${EXEC_ARGS} --selector ${WEBUI_SELECTOR}"
fi

ENV_LINE=""
if [[ -n "${WEBUI_SECRET}" ]]; then
  ENV_LINE="Environment=SING_BOX_WEBUI_SECRET=${WEBUI_SECRET}"
fi

log "Installing systemd service /etc/systemd/system/${SERVICE_NAME}.service..."
cat > "/etc/systemd/system/${SERVICE_NAME}.service" <<EOF
[Unit]
Description=sing-box Gateway Core + Embedded Web GUI
Documentation=https://github.com/matteverett1102/sing-box/tree/sb-webui
After=network-online.target nss-lookup.target
Wants=network-online.target

[Service]
Type=simple
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW CAP_SYS_PTRACE CAP_DAC_READ_SEARCH
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW CAP_SYS_PTRACE CAP_DAC_READ_SEARCH
${ENV_LINE}
ExecStart=${INSTALL_BIN} ${EXEC_ARGS}
ExecReload=/bin/kill -HUP \$MAINPID
Restart=on-failure
RestartSec=5s
LimitNOFILE=infinity

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now "${SERVICE_NAME}.service"

LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
WEBUI_PORT="${WEBUI_LISTEN##*:}"

echo ""
log "Deployment complete!"
echo "  Service status : systemctl status ${SERVICE_NAME}"
echo "  Live logs      : journalctl -u ${SERVICE_NAME} -f"
echo "  Config file    : ${CONFIG_PATH}"
echo "  Web GUI URL    : http://${LAN_IP:-<server-ip>}:${WEBUI_PORT}"
echo ""
