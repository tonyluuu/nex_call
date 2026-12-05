#!/usr/bin/env bash
# 在一台全新的服务器上初始化 NexCall 服务端（宝塔 Nginx 前置反代模式）。
#
# 用法：
#   git clone https://github.com/tonyluuu/nex_call.git /opt/nex_call
#   cd /opt/nex_call && sudo ./deploy/bootstrap-host.sh
#
# 做的事：
#   1. 检查 Docker、8081 端口、内核参数
#   2. 拉最新代码，构建网页产物
#   3. 准备 deploy/.env（域名、公网 IP、三把密钥）
#   4. docker compose up -d --build
#
# 证书不在这里签：TLS 由前面的宝塔 Nginx 终结，证书在宝塔面板申请和续期。
# 脚本跑完后按提示去面板里配站点、反代和证书。
#
# 参数：
#   --dir <path>        安装目录，默认 /opt/nex_call
#   --env-from <file>   复用旧机器的 .env（脚本只改 PUBLIC_HOST / PUBLIC_IP）
#   --host <domain>     对外域名，例如 call.example.com
#   --ip <addr>         本机公网 IP（不填自动探测）
#   --skip-web          跳过网页构建
#   --install-docker    Docker 缺失时尝试用 apt 安装
set -euo pipefail

DIR=/opt/nex_call
HOST=""
IP=""
ENV_FROM=""
SKIP_WEB=0
INSTALL_DOCKER=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dir) DIR="$2"; shift 2 ;;
    --host) HOST="$2"; shift 2 ;;
    --ip) IP="$2"; shift 2 ;;
    --env-from) ENV_FROM="$2"; shift 2 ;;
    --skip-web) SKIP_WEB=1; shift ;;
    --install-docker) INSTALL_DOCKER=1; shift ;;
    -h|--help) sed -n '2,26p' "$0"; exit 0 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

log() { echo "[$(date '+%F %T')] $*"; }
die() { echo "错误: $*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "请用 sudo 运行"

# ---------- 1. Docker ----------
if ! command -v docker >/dev/null 2>&1; then
  if [[ $INSTALL_DOCKER -eq 1 ]]; then
    log "安装 Docker..."
    apt-get update -y
    apt-get install -y docker.io docker-compose-plugin || apt-get install -y docker.io docker-compose
    systemctl enable --now docker
  else
    die "没装 Docker。加 --install-docker 让脚本安装，或先执行：
  apt-get update && apt-get install -y docker.io docker-compose-plugin && systemctl enable --now docker"
  fi
fi
docker compose version >/dev/null 2>&1 || die "缺少 docker compose 插件（docker-compose-plugin）"
systemctl enable --now docker >/dev/null 2>&1 || true

# ---------- 2. 端口 ----------
# Caddy 只监听 127.0.0.1:8081，80/443 归宝塔 Nginx。
port_busy() {
  local port="$1"
  if command -v ss >/dev/null 2>&1; then
    ss -lntu 2>/dev/null | awk -v p=":$port" '{for (i=1; i<=NF; i++) if ($i ~ p"$") found=1} END {exit !found}'
  elif command -v netstat >/dev/null 2>&1; then
    netstat -lntu 2>/dev/null | awk -v p=":$port" '{for (i=1; i<=NF; i++) if ($i ~ p"$") found=1} END {exit !found}'
  else
    return 1
  fi
}

if port_busy 8081; then
  log "端口 8081 已被占用："
  (ss -lntup 2>/dev/null || netstat -lntup 2>/dev/null || true) | grep -E "[:.]8081[[:space:]]" >&2 || true
  die "Caddy 需要 127.0.0.1:8081，先把这个端口腾出来"
fi

if port_busy 80 || port_busy 443; then
  if ps -ef | grep -q '[n]ginx'; then
    log "80/443 由宝塔 Nginx 占用，符合前置反代方案，保持不动"
  else
    log "80/443 被占用但没看到 nginx 进程，请确认占用的是什么"
  fi
else
  log "80/443 是空的。这套部署需要宝塔 Nginx 在前面终结 TLS，"
  log "没有它就没有 HTTPS，浏览器不会开放麦克风。"
fi

# ---------- 3. 内核参数 ----------
echo 'net.core.rmem_max=5000000' > /etc/sysctl.d/60-livekit.conf
sysctl --system >/dev/null 2>&1 || true

# ---------- 4. 代码 ----------
if [[ ! -d "$DIR/.git" ]]; then
  die "没有找到 $DIR 的 git 仓库，请先 clone：
  git clone https://github.com/tonyluuu/nex_call.git $DIR"
fi
git -C "$DIR" pull --ff-only || log "git pull 失败，继续用当前代码"

# web/dist 会被 Caddy 挂载，也会由 web 工作流 rsync 进来。
# 先建好并把属主设成仓库属主，否则 rsync 会因为权限失败。
mkdir -p "$DIR/web/dist"
DEPLOY_OWNER="$(stat -c %U "$DIR" 2>/dev/null || echo root)"
chown -R "$DEPLOY_OWNER" "$DIR/web/dist"

# ---------- 5. 网页产物 ----------
if [[ $SKIP_WEB -eq 0 ]]; then
  if command -v npm >/dev/null 2>&1; then
    log "构建网页..."
    (cd "$DIR/web" && npm ci && npm run build)
    chown -R "$DEPLOY_OWNER" "$DIR/web/dist"
  else
    log "服务器上没有 npm，跳过网页构建。改用 GitHub Actions 的 web 工作流推送 web/dist，"
    log "或本地构建后 rsync 到 $DIR/web/dist/（Caddy 直接读这个目录）。"
  fi
fi

# ---------- 6. .env ----------
ENVFILE="$DIR/deploy/.env"
mkdir -p "$DIR/deploy"
if [[ -n "$ENV_FROM" ]]; then
  [[ -f "$ENV_FROM" ]] || die "找不到 $ENV_FROM"
  cp "$ENV_FROM" "$ENVFILE"
  log "已复用 $ENV_FROM 的 .env"
elif [[ -f "$ENVFILE" ]]; then
  log "沿用已有的 $ENVFILE，不覆盖"
else
  cp "$DIR/deploy/.env.example" "$ENVFILE"
  sed -i "s|^LIVEKIT_API_KEY=.*|LIVEKIT_API_KEY=API$(openssl rand -hex 8)|" "$ENVFILE"
  sed -i "s|^LIVEKIT_API_SECRET=.*|LIVEKIT_API_SECRET=$(openssl rand -base64 32)|" "$ENVFILE"
  sed -i "s|^SESSION_SECRET=.*|SESSION_SECRET=$(openssl rand -base64 32)|" "$ENVFILE"
  log "已生成 $ENVFILE（含新密钥）"
fi

# 域名
if [[ -n "$HOST" ]]; then
  sed -i "s|^PUBLIC_HOST=.*|PUBLIC_HOST=$HOST|" "$ENVFILE"
fi
if [[ -z "$(grep -E '^PUBLIC_HOST=.+' "$ENVFILE" || true)" ]]; then
  read -rp "对外域名: " HOST
  [[ -n "$HOST" ]] || die "必须填写 PUBLIC_HOST"
  sed -i "s|^PUBLIC_HOST=.*|PUBLIC_HOST=$HOST|" "$ENVFILE"
fi

# 公网 IP（只给 LiveKit 宣告媒体候选地址用）
if [[ -n "$IP" ]]; then
  sed -i "s|^PUBLIC_IP=.*|PUBLIC_IP=$IP|" "$ENVFILE"
fi
if [[ -z "$(grep -E '^PUBLIC_IP=.+' "$ENVFILE" || true)" ]]; then
  IP="$(curl -fsS --max-time 5 https://api.ipify.org || true)"
  [[ -n "$IP" ]] || die "探测不到公网 IP，请用 --ip 指定"
  sed -i "s|^PUBLIC_IP=.*|PUBLIC_IP=$IP|" "$ENVFILE"
  log "探测到公网 IP: $IP"
fi

chmod 600 "$ENVFILE"
log ".env 已就绪：$(grep -E '^(PUBLIC_HOST|PUBLIC_IP)=' "$ENVFILE" | tr '\n' ' ')"

# ---------- 7. 启动 ----------
log "启动服务..."
(cd "$DIR/deploy" && docker compose up -d --build)

PH="$(grep -E '^PUBLIC_HOST=' "$ENVFILE" | cut -d= -f2-)"
cat <<EOF

===== 服务已启动，还需要在宝塔面板里配三件事 =====

1. 添加站点：域名 $PH，PHP 版本选「纯静态」，根目录 /www/wwwroot/$PH
2. 站点 → 配置文件：把 $DIR/deploy/nginx/nexcall-site.conf 里的 server 块贴进去
   （server_name 改成 $PH。不要用面板的「反向代理」UI，它剥不掉 /nexcall 前缀）
3. 站点 → SSL → Let's Encrypt：申请证书，签完开启强制 HTTPS（续期由宝塔负责）

然后：

4. 打开网页：https://$PH/nexcall/
5. 建网页用户（管理员）：
     cd $DIR/deploy && docker compose exec call-server call-server user add admin --admin
6. 登记香橙派设备（DEVICE_SECRET 只显示一次，抄下来写进派上的 device.env）：
     cd $DIR/deploy && docker compose exec call-server call-server device add pi1 客厅
7. 派上改 SERVER_URL 为 https://$PH/nexcall，然后 sudo systemctl restart device-agent
8. GitHub Actions Secrets 把 VPS_HOST 改成 $IP，然后手动跑一次 server 工作流验证自动部署

安全组放通：TCP 80、443、7881；UDP 7882、3478（走 TURN 中继再放 30000-30100）。7880、8080 不要对公网开放。
EOF
