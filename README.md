# NexCall：香橙派 Zero2 与浏览器实时语音通话

基于 WebRTC 的全双工语音通话。服务器上运行 LiveKit（SFU，内置 TURN）、业务服务 call-server 和 Caddy；香橙派 Zero2 运行 device-agent；浏览器和手机直接打开网页通话。服务端用域名 + HTTPS，域名解析到服务器公网 IP；换机器时只改 DNS 解析，客户端配置都不用动。

链路：客户端 → 宝塔 Nginx（443，终结 TLS，证书由面板申请和续期）→ Caddy（`127.0.0.1:8081`，做 `/nexcall` 路径分发和前端静态页）→ call-server / LiveKit。媒体流和 TURN 直连公网 IP，不经过这两层代理。

```
nex_call/
  server/   call-server（Go）：登录、设备注册、呼叫信令、LiveKit Token、SQLite 通话记录
  device/   device-agent（Go，arm64）：PipeWire 或 PulseAudio 音频 + Opus + LiveKit，按键/LED，断线重连；房间空闲时可连官方小智云
  web/      网页端（Vite + TypeScript + livekit-client）：通话、通话记录、管理
  music/    香橙派本地网页（Flask，:8090）：音乐播放、小智AI、通话设置
  deploy/   docker-compose、Caddyfile、livekit.yaml、宝塔站点配置模板、新机初始化脚本；device/ 下是香橙派的配置和脚本
```

## 一、服务端部署

1. 准备：Docker + Docker Compose；一个域名（例如 `call.example.com`），A 记录解析到服务器公网 IP。
2. 安全组放通：TCP 80、443、7881；UDP 7882、3478。7880、8080 不要对公网开放。
   如果 LiveKit 日志显示有客户端走 TURN 中继，再放通 UDP 30000-30100。
3. 内核参数（LiveKit 推荐）：
   ```bash
   echo 'net.core.rmem_max=5000000' | sudo tee /etc/sysctl.d/60-livekit.conf && sudo sysctl --system
   ```
4. 拷贝仓库到 `/opt/nex_call`，构建网页（在服务器或本地均可，产物在 `web/dist`）：
   ```bash
   cd web && npm ci && npm run build
   ```
5. 准备配置并启动：
   ```bash
   cd deploy
   cp .env.example .env    # 填写 PUBLIC_HOST、PUBLIC_IP、LIVEKIT_API_KEY/SECRET、SESSION_SECRET
   docker compose up -d --build
   ```
6. 在宝塔面板里配站点和证书（见下面「宝塔面板配置」）：
   添加站点 → 用 `deploy/nginx/nexcall-site.conf` 的 server 块替换站点配置 → 申请 Let's Encrypt 证书。
7. 添加网页用户和设备：
   ```bash
   docker compose exec call-server call-server user add alice          # 交互输入密码
   docker compose exec call-server call-server user add admin --admin  # 管理员：可看全部通话、移出网页参与者
   docker compose exec call-server call-server device add pi1 客厅      # 输出 DEVICE_ID / DEVICE_SECRET，只显示一次
   ```
   已有用户改角色：`call-server user role alice admin`。
8. 浏览器访问 `https://<域名>/nexcall/`。登录后能看到设备、在线用户和进行中的通话。根路径 `/` 不会跳转。

网页、接口、信令和 LiveKit 都挂在 `/nexcall` 下。香橙派的 `SERVER_URL` 也要带这个前缀。

换服务器（迁到新机器、新 IP）见 [`deploy/MIGRATION.md`](deploy/MIGRATION.md)，新机初始化用 `sudo ./deploy/bootstrap-host.sh --host <域名>`。

### 宝塔面板配置

1. **网站 → 添加站点**：域名填 `<域名>`，PHP 版本选「纯静态」，根目录 `/www/wwwroot/<域名>`。
2. **网站 → 配置文件**：把 `deploy/nginx/nexcall-site.conf` 里的 `server` 块贴进去，替换默认配置，
   并把 `server_name` 改成实际域名。
   不要用面板的「反向代理」UI——它生成的 `proxy_pass` 不带尾斜杠，剥不掉 `/nexcall` 前缀，接口会全部 404。
3. **网站 → SSL → Let's Encrypt**：申请证书（宝塔自己在 80 上应答 HTTP-01 校验），签完开启强制 HTTPS。
   证书续期由宝塔负责，不用再配定时任务。

改完在面板保存会自动重载 Nginx，也可以手动 `/www/server/nginx/sbin/nginx -t && /www/server/nginx/sbin/nginx -s reload`。

### 自动部署

首次部署仍按上面 1–8 步完成：服务器上要先有 Docker、`/opt/nex_call/deploy/.env`，SSH 用户要能写 `/opt/nex_call` 并执行 `docker`。之后三条工作流按改动的目录分别运行，也可以在 Actions 页手动运行其中一条：

- `web`：`web/` 有变更时构建网页，只同步 `web/dist`。Caddy 直接读这个目录，不重编镜像、不重启容器。
- `server`：`server/` 或 `deploy/`（不含 `deploy/device/`）有变更时，把源码同步到服务器（排除 `.env`），再在服务器上 `docker compose up -d --build`，并 reload 一次 Caddy 让新的 Caddyfile 生效。镜像层缓存在服务器本地，依赖没变时只重编 Go 代码。
- `device`：见第二节。只打包二进制，不连接服务器。

`web` 和 `server` 同时触发时会排队，避免两次部署一起写服务器。两条都不修改 `.env`、证书、SQLite 数据卷，也不改安全组。

仓库 Secrets（`web` 和 `server` 共用）：

- `VPS_HOST`：公网 IP
- `VPS_USER`：SSH 用户
- `VPS_SSH_KEY`：私钥全文（含 BEGIN/END 行，不能带口令）
- `VPS_SSH_PORT`：可选，默认 22

### 通话方式

- 每台 Pi 连上后一直待在自己的房间里，没有网页用户时麦克风静音，有人进入就开麦。网页点「进入」直接通话，Pi 不用接听。
- 网页呼叫另一个网页时，对方自动进入同一个临时房间；其他人可以在「进行中的通话」里加入。最后一名网页用户离开后，这次通话结束。
- 一个人同时只在一个房间里。登录后有三个标签：「通话」「通话记录」「管理」。管理员的记录标题是「通话记录（全部）」，可以展开每条记录，也能把网页参与者移出房间（不能移出 Pi）。普通用户看到的是自己的「通话记录」。
- 管理员在「管理」页新增用户时，密码至少 8 位，并得到一条免密登录链接。链接里是用户名和加密凭证，没有明文密码。有效天数默认 1 天，填 0 表示不限制，最长 3650 天。改密码或重新签发后，旧链接失效。无效链接会提示改用用户名和密码登录。
- 管理员可以在设备卡片上调节喇叭和麦克风（0–200%，超过 100% 是软件增益）。香橙派音乐页改的是同一路系统音量，大约一秒内同步到网页；网页调完也会写回香橙派。喇叭调节停手后，香橙派播放一声短促高音；拖动过程中不响，只调麦克风不响。

## 二、香橙派

系统是 arm64（`uname -m` 为 `aarch64`），接 USB 声卡或 USB 会议麦克风。`setup.sh` 会按系统选择音频栈，虚拟设备名都是 `echo-cancel-source` / `echo-cancel-sink`：

- Armbian / Debian bookworm：PipeWire。
- 已经在用的 Ubuntu 18.04（Orange Pi 官方 Bionic 镜像）：没有 PipeWire，改用 PulseAudio 11 的 WebRTC 回声消除。内核要在 3.2 以上，这套官方镜像一般是 4.9 或更新。

1. 下载部署包。在 Actions 的 `device` 运行里下载 artifact `nexcall-device-linux-arm64`，里面是 `nexcall-device-linux-arm64.tar.gz`。二进制按 Ubuntu 18.04（glibc 2.27）构建，bookworm 和 18.04 都能直接安装，并带上安装脚本和回声消除配置。手动运行该工作流，或 `device/`、`deploy/device/` 有变更并推送到 `main` 时自动打包。派上已有的 `device.env` 不会被覆盖。
   ```bash
   tar -xzf nexcall-device-linux-arm64.tar.gz
   cd nexcall-device
   ```
2. 初始化音频环境并自检：
   ```bash
   ./setup.sh && ./audio-test.sh
   ```
   Ubuntu 18.04 若 `apt-get update` 失败，把源里的 `ports.ubuntu.com` 换成 `old-releases.ubuntu.com`，路径仍是 `ubuntu-ports`。
3. 安装为 systemd 服务并填写配置：
   ```bash
   ./install.sh
   sudo nano /etc/nexcall/device.env     # SERVER_URL=https://<域名>/nexcall、DEVICE_ID、DEVICE_SECRET
   sudo systemctl restart device-agent && journalctl -u device-agent -f
   ```
   也可以不下载部署包，在源码的 `deploy/device/` 里执行同样的脚本。二进制另外准备：
   - 在电脑上打出同一份二进制：`cd device && docker buildx build --platform linux/arm64 -f Dockerfile.bionic -o type=local,dest=./dist .`，再 `./install.sh ../device/dist/device-agent`。
   - 在香橙派上直接编译（官方 Go 压缩包是静态链接的，18.04 能跑）：`export PATH=$PATH:/usr/local/go/bin` 后执行 `cd device && CGO_ENABLED=1 go build -tags nolibopusfile -o device-agent ./cmd/device-agent`。18.04 自带的 libopus 过旧，`setup.sh` 会另装 1.3.1。内存只有 1GB 时先加交换分区，否则编译会被杀掉：`sudo fallocate -l 2G /swapfile && sudo chmod 600 /swapfile && sudo mkswap /swapfile && sudo swapon /swapfile`

按键与指示灯（`BUTTON_LINE` / `LED_LINE` 用 `gpioinfo` 查线号；Ubuntu 18.04 源里通常没有这个命令，不用按键和灯时保持 `-1`）：

| 状态 | 短按 | LED |
| --- | --- | --- |
| 离线 | 无作用 | 慢闪 |
| 在房间待命（无人） | 提醒 `CALL_TARGET`（为空则所有在线网页） | 每 3 秒闪一下 |
| 有人在房间 | 切换静音 | 常亮；静音时快闪 |

没接按键时可以用信号模拟短按：`sudo systemctl kill -s USR1 device-agent`。

调试时可以跳过 call-server，直接用 Token 进房：
```bash
# 服务器上签一个 Token
docker compose exec call-server call-server token test-room device:pi1
# 香橙派上直连，-test-tone 用 440Hz 测试音代替麦克风
device-agent -livekit-url wss://<域名>/nexcall -token <TOKEN> [-test-tone]
```

### 香橙派音乐与通话设置（可选）

`music/` 是一个独立的 Flask 小服务，浏览器打开 `http://<香橙派IP>:8090`。页面分成三个标签。刷新留在当前标签；新开的浏览器标签从「音乐播放」开始。

标签上方是服务状态栏，显示信令服务器、NexCall 房间、小智语音和小智 MCP 是否连上。数据来自 device-agent 写的 `/run/nexcall/device-status`（`DEVICE_STATUS_FILE`）和小智状态文件；超过 30 秒没刷新时提示「device-agent 未运行」。

- **音乐播放**：拖拽上传、删除 MP3，播放、暂停、拖动进度、上一曲 / 下一曲（播完自动下一曲），并显示封面、标签和存储空间占用。声音走 `echo-cancel-sink`，通话时不会把音乐回传给网页。音乐在播放或暂停时，切到其他标签仍保留底部播放条；已经停止时隐藏。
- **小智AI**：语音开关、重启、小智控制台、连接状态和验证码。语音关闭时提示「打开语音时可实时与小智进行通话」。打开语音或点重启后先显示灰色的「连接中」，进入「聆听中」或「说话中」后指示灯变绿。聆听中时显示麦克风电平。卡片下面是对话显示屏，见「接入小智」。
- **通话设置**：来电提示音、开机提示音、喇叭和麦克风音量、麦克风电平、录音、降噪开关。来电提示音可选「无提示音」（直接接通），或在六种短滴里选一种（一声短滴、滴滴两声、高音短促、低音一声、电话铃、三声短滴）。开机提示音同样可选，默认「滴滴两声」：每次香橙派开机、音乐服务能正常应答后响一次，只重启服务不会再响（按内核的 boot_id 判断，记在 `/var/lib/nexcall-music/.boot-chime`）。喇叭滑块松开时播放「高音短促」。麦克风电平看的是 USB 声卡送来的声音，还没进降噪。录音最长 3 分钟，录的是通话用的单声道，通话中不能录。降噪只有开关，没有强度。

```bash
cd music && ./install.sh     # 安装 mpg123，复制到 /opt/nexcall-music，注册 nexcall-music 服务
```

曲目和设置放在 `/var/lib/nexcall-music`。

- device-agent 把通话状态写到 `/run/nexcall/call-state`（`CALL_STATE_FILE`）。有网页用户进房时播放器自动暂停，挂断后不会自动继续。接通前向本机 `MUSIC_URL`（默认 `http://127.0.0.1:8090`）请求所选短滴；选了「无提示音」时直接进房。小智开始说话时也会暂停，说完不自动续播；小智点的歌例外，说完会接着放。
- 音乐页和网页管理改的是同一路 PulseAudio 音量。device-agent 在线时大约每秒看一次，有变化就上报给网页。
- 没有登录保护，只在局域网使用，不要把 8090 端口映射到公网。

### 接入小智（可选）

房间里没有网页用户时，香橙派用同一只回声消除麦克风连接[官方小智云](https://xiaozhi.me)。识别、对话和合成都在云端，派上只负责收发语音。有人进房，或正在播放来电提示时，小智马上停止，麦克风和喇叭只给通话。最后一名网页用户离开后，小智恢复聆听。短按仍然是空闲时提醒网页、通话中切换静音。

默认关闭。`device.env` 里不写 `XIAOZHI_ENABLED`，或写成 `false`，通话行为和没接小智时一样。派上的 `device-agent` 必须是包含这次改动的版本，只改配置、不更新二进制不会生效。

1. 编辑 `/etc/nexcall/device.env`，加上：

   ```bash
   XIAOZHI_ENABLED=true
   XIAOZHI_OTA_URL=https://api.tenclass.net/xiaozhi/ota/
   XIAOZHI_STATE_DIR=/var/lib/nexcall
   XIAOZHI_STATUS_FILE=/run/nexcall/xiaozhi-status
   ```

   `XIAOZHI_OTA_URL`、`XIAOZHI_STATE_DIR`、`XIAOZHI_STATUS_FILE` 可以不写，默认就是上面这三项。身份和访问令牌保存在 `/var/lib/nexcall/xiaozhi.json`，权限 0600。不要把这个文件拷到另一台设备，否则两台会被当成同一台。

2. 重启：

   ```bash
   sudo systemctl restart device-agent
   ```

3. 第一次要绑定。下面任一处都能看到 6 位验证码：

   ```bash
   journalctl -u device-agent -f
   ```

   或打开 `http://<香橙派IP>:8090`，进入「小智AI」。页面上会写「待绑定」，下面是验证码。

4. 用浏览器打开 https://xiaozhi.me ，登录后添加设备，填入这个验证码。绑定成功后，日志和页面会变成「聆听中」，不用再填。「小智控制台」按钮也会打开这个网站。

使用时，确认网页上没有人留在这台派的房间里，并且「语音」是打开的，直接对着麦克风说话。小智没有唤醒词，房间空闲时会一直听。音色在小智控制台的智能体里设置，派上不能改。小智回答时页面显示「说话中」，正在播放的音乐会暂停，说完不会自动接着播。网页用户进入房间后面板变成「已暂停」，通话结束后回到「聆听中」。

「语音」开关会记住，偏好放在 `/var/lib/nexcall-music`。关掉后状态是灰色的「已关闭」。再打开或点「重启」时，先显示灰色「连接中」，连上后指示灯变绿。「重启」只重新连接小智，当前通话不会断开。开关写在 `/run/nexcall/xiaozhi-control`，`device-agent` 大约每 300 毫秒读一次。

对话显示在小智AI卡片下面。你的话在右边，小智说的话在左边；同一次回复的几句放在一起，并带上时间。只保留最近 100 条，写在 `/var/lib/nexcall/xiaozhi-dialogue.json`（权限 0600），重启后还在。工具调用（例如查天气时的 `get_weather`）不会记下来，页面上只有实际说出来的句子。关掉语音、暂停或重启都不清空这些记录。

小智需要派能访问 `api.tenclass.net` 的 HTTPS 和 WebSocket。连不上时 `journalctl -u device-agent` 里会看到重试日志。

## 三、本地开发

需要 Go 1.26+、Node 22+、Docker。系统 Go 较旧时在 `server/`、`device/` 目录下执行命令会自动切换工具链（仓库根目录的 `go.work` 需要 Go 1.26 才能直接用）。

```bash
# LiveKit 开发服务器（密钥 devkey / secret）
docker run -d --name lk-dev -p 7880:7880 -p 7881:7881 -p 7882:7882/udp \
  livekit/livekit-server --dev --bind 0.0.0.0 --node-ip 127.0.0.1

# call-server
cd server
export LIVEKIT_URL=ws://localhost:7880 LIVEKIT_API_KEY=devkey LIVEKIT_API_SECRET=secret \
       SESSION_SECRET=local-dev-session-secret WEB_DIR=../web/dist
go run ./cmd/call-server user add alice password123
go run ./cmd/call-server device add pi1 测试设备
go run ./cmd/call-server serve

# 网页：npm run dev 后打开 http://localhost:5173/nexcall/（Vite 把 /nexcall/api 和 /nexcall/ws 代理到 8080）
cd web && npm install && npm run dev
```

测试：`cd server && go test -race ./...`；设备端的纯 Go 部分 `cd device && CGO_ENABLED=0 go test ./internal/jitter ./internal/playout ./internal/agent ./internal/gpio ./internal/xiaozhi`，全部测试（含 cgo）在 `device/Dockerfile` 构建时执行。音乐页的小智状态解析：`cd music && python3 xiaozhi_test.py`。

## 四、调优参数与实测

device-agent 每 10 秒打印一次 `call stats`：收发包数、丢包、FEC 恢复、PLC、迟到、欠载、抖动缓冲当前深度和目标深度。

抖动缓冲是自适应的：初始目标深度为 `JITTER_TARGET_MS`（默认 60ms），出现迟到包就加深一帧，最多加到 `JITTER_MAX_MS` 的一半；稳定 10 秒后逐步回落；积压过深时丢弃最旧的帧以控制延迟。

用 `tc netem` 在本地实测（两台 device-agent 经 LiveKit 互通，每个方向每秒 50 包）：

| 网络条件 | 结果 |
| --- | --- |
| 无损伤 | 丢包、迟到、欠载均为 0，目标深度保持 60ms |
| 上下行各丢 10%、延迟 30±20ms | 约 81% 的丢包由 Opus 带内 FEC 恢复，其余 PLC 补偿；欠载 0～1 次，目标深度不变 |
| 上下行各延迟 50±40ms | 目标深度自适应到 140ms，迟到率约 3%（固定 60ms 时约 7%） |

单向延迟大致由这几部分组成：声卡缓冲（`AUDIO_PERIOD_MS` × 3）+ 20ms 编码帧 + 网络 + 抖动缓冲（60ms 起）。

回声消除只能在真机上调：先跑 `deploy/device/audio-test.sh` 对比原始和消回声后的录音；效果不好时降低喇叭音量、拉开喇叭与麦克风距离，或换用带硬件回声消除的 USB 会议麦克风。

## 五、常见问题

- 网页提示"不是 HTTPS"：浏览器只在 HTTPS 或 localhost 下开放麦克风，必须通过 `https://<域名>/nexcall/` 访问。
- 从旧版升级：推送到 `main` 后，`web/` 的变更只更新网页，`server/` 或 `deploy/`（不含 `deploy/device/`）的变更才重建 call-server。香橙派下载 `device` 工作流的 `nexcall-device-linux-arm64`（Ubuntu 18.04 和 bookworm 都能用），解压后执行 `./install.sh`。只换二进制、脚本没变时也可以 `sudo systemctl restart device-agent`。`SERVER_URL` 须为 `https://<域名>/nexcall`。需要管理员时执行 `call-server user role <用户名> admin`。旧的一对一振铃呼叫不再使用。
- 能登录但通话无声：检查安全组是否放通 UDP 7882 / TCP 7881，以及 LiveKit 日志里的 `nodeIP` 是否为公网 IP。
- 设备一直重连并提示 `unauthorized`：`DEVICE_SECRET` 不对，重新执行 `call-server device add` 生成新密钥。
- 网页能打开但接口全 404：宝塔站点用了面板的「反向代理」UI，`proxy_pass` 没带尾斜杠，`/nexcall` 前缀没剥掉。改成 `deploy/nginx/nexcall-site.conf` 里的写法。

## 六、服务端部署排错

宝塔前置反代模式下踩过的问题。

### 接口 404 / 页面打不开

先分清是哪一层的问题：

```bash
# 1. Caddy 活吗
curl -s http://127.0.0.1:8081/nexcall/healthz        # 期望 ok
# 2. Nginx 能转到 Caddy 吗
curl -s -H 'Host: <域名>' http://127.0.0.1:8081/healthz
# 3. Nginx 自己的错误日志
tail -50 /www/wwwlogs/<域名>.error.log
```

`proxy_pass http://127.0.0.1:8081;` 末尾的斜杠不能少：少了就剥不掉 `/nexcall` 前缀，`/nexcall/api/login` 会变成 `/nexcall/api/login` 发给 call-server，路由表里没有这个路径。

### 通话中途断线

宝塔站点的 `proxy_read_timeout` 默认 60 秒，信令是长连接，60 秒没数据就被掐断。站点配置里要有：

```nginx
proxy_read_timeout 3600s;
proxy_send_timeout 3600s;
```

### 宝塔 Nginx 占用 80/443

这套部署就是要 Nginx 占着 80/443，它在前面终结 TLS，Caddy 只监听 `127.0.0.1:8081`。两者不冲突。

但宝塔的 Nginx **不是** systemd 服务，`systemctl stop nginx` 停不掉它：

```bash
ss -lntup | grep -E ':80|:443'
ps -ef | grep '[n]ginx'
/etc/init.d/nginx stop                                   # 或 /www/server/nginx/sbin/nginx -s stop
update-rc.d nginx disable                                # 关开机自启
```

如果这台机器上的 Nginx 要停掉（比如换成纯 Caddy 直连 443），面板里也要点停止并关掉「进程守护」，否则它会自动把 Nginx 拉起来。

### `docker compose up` 卡在构建 call-server

国内服务器访问 `proxy.golang.org` 经常极慢或一直挂起，日志停在 `RUN go mod download` 十几分钟，网卡 `rxkB/s` 只有约 1KB。Ctrl+C 后确认 `server/Dockerfile` 里有 `ENV GOPROXY=https://goproxy.cn,direct`，再 `docker compose build call-server`。BuildKit 构建时 `docker ps -a` 可能是空的，这是正常的。

### `.env` 各项用途

- `PUBLIC_HOST`：对外域名。LiveKit 信令地址（`wss://<域名>/nexcall`）用它，客户端拿到的就是这个地址；宝塔站点的 `server_name` 也要和它一致。
- `PUBLIC_IP`：本机公网 IP，只给 LiveKit 宣告 ICE 候选地址（`--node-ip`）用，不影响用户访问的地址。换机器换 IP 后要改这一项。
- `LIVEKIT_API_KEY`、`LIVEKIT_API_SECRET`、`SESSION_SECRET`：给 `docker compose` 用，部署时一起填。

证书不在 `.env` 里，由宝塔面板管理。
