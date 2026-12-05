# 服务端迁移手册

把 NexCall 服务端从一台机器搬到另一台机器。仓库改成域名模式后，换机器只要改一条 DNS 解析，
客户端（香橙派、浏览器）不用动。

当前部署形态是**宝塔 Nginx 前置反代**：宝塔 Nginx 占着 80/443 终结 TLS，证书在面板申请和续期；
Caddy 只监听 `127.0.0.1:8081`，负责 `/nexcall` 路径分发和前端静态页。

```
客户端 → 宝塔 Nginx:443 (TLS) → Caddy:8081 → call-server:8080 / LiveKit:7880
媒体流 UDP 7882、TCP 7881、TURN 3478 直连公网 IP，不经过上面两层
```

## 一、迁移前先想清楚三件事

| 问题 | 影响 |
| --- | --- |
| DNS 解析能不能改 | 改不了就只能继续用 IP，证书和香橙派配置都要跟着改 |
| 旧机器的数据还在不在 | 旧机器已销毁 = 用户、设备密钥、通话记录全部丢失，要重建 |
| 新旧机器的公网 IP 是否相同 | 不同的话，LiveKit 的媒体候选地址要改（`PUBLIC_IP`） |

本项目只有两处有状态：

- `deploy/.env`：三把密钥（LiveKit API key/secret、Session secret）+ 域名 + 公网 IP
- Docker 卷 `nex-call_server_data`：`/data/nexcall.db`，用户、设备密钥（SHA-256）、通话记录

证书在宝塔面板里（不在服务器上），代码、前端产物、香橙派上的音频/小智/音乐都能重建或原样保留。

## 二、准备域名和宝塔站点

1. 准备一个域名，例如 `call.example.com`，加一条 A 记录指向新机器公网 IP。
   换机器时只改这条记录的指向，用户那边无感。
2. 安全组放通：TCP 80、443、7881；UDP 7882、3478；走 TURN 中继再放 UDP 30000-30100。
   7880、8080 不要对公网开放。
3. 宝塔面板里建站点：域名 `call.example.com`，PHP 版本选「纯静态」。
4. DNS 生效后再申请证书——宝塔的 Let's Encrypt 走 HTTP-01，需要 80 端口对本域名可达。

## 三、新机初始化

```bash
# 1. 装 Docker
apt-get update && apt-get install -y docker.io docker-compose-plugin
systemctl enable --now docker

# 2. 确认 8081 空闲（Caddy 要用）
ss -lntup | grep -E ':8081'

# 3. 拉代码并初始化
git clone https://github.com/tonyluuu/nex_call.git /opt/nex_call
cd /opt/nex_call
sudo ./deploy/bootstrap-host.sh --host call.example.com
```

`bootstrap-host.sh` 会依次做完：检查 Docker 和 8081 端口、写内核参数、拉代码、构建网页、
生成 `deploy/.env`（没有旧 `.env` 时自动生成新的三把密钥）、`docker compose up -d --build`，
最后打印宝塔面板要做的几步。

要沿用旧机器的密钥（比如免密登录链接还要保持一致）就加 `--env-from /path/to/old.env`，
脚本只会改 `PUBLIC_HOST` 和 `PUBLIC_IP`，其余保持不变。

## 四、宝塔面板配置（三步）

1. **网站 → 添加站点**：域名 `call.example.com`，PHP 版本选「纯静态」，
   根目录 `/www/wwwroot/call.example.com`。
2. **网站 → 配置文件**：把 `/opt/nex_call/deploy/nginx/nexcall-site.conf` 里的 `server` 块贴进去，
   替换默认配置，并把 `server_name` 改成实际域名。
   **不要用面板的「反向代理」UI**——它生成的 `proxy_pass` 不带尾斜杠，剥不掉 `/nexcall` 前缀，
   接口会全部 404。
3. **网站 → SSL → Let's Encrypt**：申请证书（宝塔自己在 80 上应答校验），签完开启强制 HTTPS。
   证书续期由宝塔负责，不用配定时任务。

改完在面板保存会自动重载 Nginx，也可以手动：

```bash
/www/server/nginx/sbin/nginx -t && /www/server/nginx/sbin/nginx -s reload
```

## 五、数据怎么办

### 旧机器还在（能进去）

```bash
# 旧机：停服务再拷，避免 WAL 里的数据没落盘
cd /opt/nex_call/deploy && docker compose stop call-server
sudo tar -czf /root/nexcall-db.tar.gz -C /var/lib/docker/volumes/nex-call_server_data/_data .
sudo cp deploy/.env /root/nexcall.env
docker compose start call-server
```

新机还原（先起一次生成数据卷，再覆盖数据库文件）：

```bash
cd /opt/nex_call/deploy
docker compose up -d call-server && docker compose stop call-server
sudo tar -xzf /root/nexcall-db.tar.gz -C /var/lib/docker/volumes/nex-call_server_data/_data/
sudo rm -f /var/lib/docker/volumes/nex-call_server_data/_data/nexcall.db-{wal,shm}
sudo chown 10001:10001 /var/lib/docker/volumes/nex-call_server_data/_data/nexcall.db
docker compose start call-server
```

还原后用户名、密码、设备密钥、通话记录都在，不用重建。

### 旧机器已经销毁（数据没了）

```bash
cd /opt/nex_call/deploy
# 网页用户（管理员能看全部通话记录、移出参与者）
docker compose exec call-server call-server user add admin --admin
docker compose exec call-server call-server user add alice
# 设备：输出 DEVICE_ID / DEVICE_SECRET，DEVICE_SECRET 只显示一次
docker compose exec call-server call-server device add pi1 客厅
docker compose exec call-server call-server user list
docker compose exec call-server call-server device list
```

把 `device add` 输出的 `DEVICE_SECRET` 填进香橙派的 `/etc/nexcall/device.env`。
旧密码想不忘了就重新 `user add` 覆盖。

## 六、切客户端

香橙派：

```bash
sudo nano /etc/nexcall/device.env
# SERVER_URL=https://call.example.com/nexcall   （域名没变就不用改）
# DEVICE_ID / DEVICE_SECRET 按新服务器上的登记结果填
sudo systemctl restart device-agent
journalctl -u device-agent -f
```

浏览器：把地址换成 `https://call.example.com/nexcall/`。域名没变的话，老用户重新登录即可，
已经签发的免密登录链接仍然有效（链接密钥写死在代码里，和服务器地址无关）。

香橙派上的小智绑定（`/var/lib/nexcall/xiaozhi.json`）、音乐曲目和音量设置都不在服务器上，
不用搬，也不用重新绑定小智。

## 七、GitHub Actions 自动部署

仓库 Secrets 里把 `VPS_HOST` 改成新机器公网 IP，`VPS_USER`、`VPS_SSH_KEY`、
`VPS_SSH_PORT` 跟着新机器改。新机器的 `authorized_keys` 里要有对应的部署公钥：

```bash
sudo mkdir -p ~/.ssh && sudo chmod 700 ~/.ssh
echo '部署公钥' >> ~/.ssh/authorized_keys && sudo chmod 600 ~/.ssh/authorized_keys
```

改完在 Actions 页手动跑一次 `server` 和 `web` 工作流，确认自动部署在新机器上正常。

`web` 工作流要往 `/opt/nex_call/web/dist` 写东西，这个目录得归 SSH 用户所有，
`bootstrap-host.sh` 已经建好了。

## 八、验证清单

按顺序过一遍，全绿再拆旧机器：

- [ ] `curl -s http://127.0.0.1:8081/nexcall/healthz` 返回 ok（Caddy 这一层通）
- [ ] `curl -I https://call.example.com/nexcall/` 返回 200（宝塔 Nginx 转得到 Caddy）
- [ ] 浏览器打开 `https://call.example.com/nexcall/`，登录正常
- [ ] 网页和网页互叫：对方自动进房，结束后通话记录里有一条
- [ ] 香橙派在线，网页能看到它，进房后双向有声
- [ ] `journalctl -u device-agent` 没有反复重连
- [ ] 香橙派音乐页状态栏显示信令已连接
- [ ] `docker compose logs livekit` 里 `nodeIP` 是新机器公网 IP
- [ ] 手动跑一次 `server` / `web` 工作流，不报错
- [ ] 旧机器上的服务已停、数据已备份、实例可以销毁

## 九、常见坑

- **接口全 404**：宝塔站点用了面板的「反向代理」UI，`proxy_pass` 不带尾斜杠，前缀没剥掉。
- **通话中途断线**：宝塔站点配置的 `proxy_read_timeout` 默认 60 秒，信令是长连接，
  要调到 3600s。
- **宝塔 Nginx 占用 80/443**：这是这套部署的预期形态，不用停。但它的「进程守护」开了会自动拉起 Nginx，
  需要改配置时先在面板里停掉。
- **改完 Caddyfile 不生效**：Caddyfile 是 bind mount 进去的，改了内容容器不会重建。
  手动 `docker compose exec -T caddy caddy reload --config /etc/caddy/Caddyfile --force`，
  `server` 工作流里已经带上了这一步。
- **镜像构建卡住**：国内机器访问 `proxy.golang.org` 会很慢，`server/Dockerfile` 里已经设了
  `GOPROXY=https://goproxy.cn,direct`，卡住时执行 `docker compose build call-server` 看日志。
- **宝塔的系统防火墙插件**会管 iptables，可能挡住 UDP 7882 / 3478，面板里也要放行。
- **换了机器还是老地址**：多半是 DNS 没改，或者 `.env` 里 `PUBLIC_HOST` 写错；
  `docker compose config` 可以看变量展开结果。
- **设备能进房但双方没声音（换 IP 后高发）**：设备端机器上如果装了 v2ray / clash 之类的
  TPROXY 透明代理，媒体流量会被劫持，STUN 回包源地址被改写成本机地址，
  pion 就会报 `Discard success message from (192.168.x.x:xxxx), no such remote` 然后
  ICE 一直 `checking` 直到超时。**必须把新服务器 IP 加进透明代理的直连白名单**，
  详见下面第十一节。

## 十、设备端的透明代理白名单（换 IP 必查）

设备端跑在带 v2ray 透明代理的机器上时，`config_iptable.sh` 里有一条专门给媒体流量
开的后门 —— 注释就写着「NexCall 媒体不能走透明代理，否则 STUN 回包源地址变成本机，
ICE 会丢掉」：

```bash
iptables -t mangle -A V2RAY_MASK -d <服务器公网 IP>/32 -p udp -j RETURN
iptables -t mangle -A V2RAY_MASK -d <服务器公网 IP>/32 -p tcp --dport 7881 -j RETURN
```

规则挂在 `mangle` 表的 `V2RAY_MASK` 链（本机出方向），`RETURN` 之后流量就不进 TPROXY 了。
**服务器换 IP 后这条规则不会自动跟着变**，设备端就会一直连不上媒体。

换机后按下面顺序处理：

```bash
# 1. 看当前规则里写的是哪个 IP
sudo iptables -t mangle -L V2RAY_MASK -n -v --line-numbers | head -6
sudo grep -n "V2RAY_MASK -d" /usr/local/V2RayPi/script/config_iptable.sh

# 2. 改持久化脚本（否则重启 v2ray / 重启机器就失效）
sudo sed -i "s/<旧IP>/<新IP>/g" /usr/local/V2RayPi/script/config_iptable.sh

# 3. 立即生效（不用重启 v2ray，避免打断其它设备的代理）
sudo iptables -t mangle -I V2RAY_MASK 1 -d <新IP>/32 -p udp -j RETURN
sudo iptables -t mangle -I V2RAY_MASK 2 -d <新IP>/32 -p tcp --dport 7881 -j RETURN

# 4. 重启设备端并验证
sudo systemctl restart device-agent
journalctl -u device-agent -f | grep -E "connected|call stats"
```

验证通过的标志：日志里出现 `ICE connection state changed: connected` 和 `joined room`，
服务器端 `docker compose logs livekit` 里对应参与者的 `connectionType` 是 `udp` 或 `turn`
（而不是 `unknown`）。同时 `V2RAY_MASK` 里那条 `RETURN` 规则的包计数应该在涨。

只放行 UDP 是必要的但要连 TCP 7881 一起放 —— TCP 7881 是 ICE over TCP 兜底通道，
弱网下 udp 走不通时会退到它。

## 十一、以后再换机器

域名模式下，换机器的完整流程只有：

1. 新机装 Docker，`git clone` 后 `sudo ./deploy/bootstrap-host.sh --host <同一个域名>`
2. 宝塔面板里重新建站点、贴配置、申请证书（域名不变的话证书可以重新签一张）
3. 改 DNS 的 A 记录指向新 IP
4. 旧机的数据卷拷过来（或重建用户和设备）

香橙派配置、浏览器书签都不用动，LiveKit 的 `PUBLIC_IP` 记得跟着改。
