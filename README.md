# polaris-client

Polaris 的官方统一桌面客户端（设计：Polaris 仓 `docs/design/polaris-client-plan.md`）：
一个登录、三项能力——代理、组网、远程桌面，共用同一套身份、令牌与套餐权益。

## 当前状态：F0 地基 + C1 组网（中继模式）+ PX0 代理（系统代理模式）+ Win/macOS 数据面

已实现：

- **身份**：设备本地生成 WireGuard 密钥对与 PSK，私钥从不离开设备；
  登记码向面板换取设备令牌（C0 控制面 `/api/v1/wg-client/*`），
  状态存系统级目录（Linux `/var/lib/polaris-client`、Windows
  `ProgramData\PolarisClient`、macOS `Application Support`），文件 0600。
- **同步引擎（daemon）**：持令牌长轮询每个入站的 peer 快照，版本推进、
  变更才重渲染；每 30 秒上报局域网端点候选（NAT 类型探测是 C2，本批报
  `unknown`）；面板吊销设备时拆隧道并退出。
- **组网数据面（中继模式）**：wireguard-go 用户态接口，按快照渲染单个
  hub peer（keepalive 25s；组网模式 AllowedIPs = 地址池 + 推送路由 +
  全部设备宣告子网；全隧道 = `0.0.0.0/0`）。Linux 用 netlink 配址/路由；
  Windows 用 Wintun + netsh（需把 `wintun.dll` 放在 exe 同目录、管理员
  运行）；macOS 用 utun + ifconfig/route（root 守护进程）。**Win/macOS
  数据面已实现但未经真机验证**，验收点是真机连通冒烟。DNS 下发已随配置
  保存，Linux/macOS 尚未写入系统解析器（Windows 经 netsh 设主 DNS）。
- **代理模块（PX0，系统代理模式）**：daemon 优先用设备令牌向面板拉
  订阅（`GET /wg-client/subscription`，Polaris #724 起），失败才回退
  `proxy set-url <订阅地址>` 手贴的地址；拉到配置后补齐本地 mixed 入站（127.0.0.1:2080）、
  以**外挂 sing-box 二进制**子进程方式监督运行（状态目录 `bin/` 或 PATH；
  两处都没有时 daemon 自动下载钉版 v1.13.5 官方 Release 并按官方
  SHA-256 校验后落 `bin/`），并设置/还原操作系统代理（Windows 注册表、macOS
  networksetup 的 Wi-Fi 服务、Linux GNOME gsettings）。
- **代理 TUN 模式（PX1）**：`polaris-client proxy mode tun|system` 切换
  （标记文件、daemon 实时生效）。TUN 模式用 sing-box 的 tun 入站
  （polaris-proxy、auto_route、gvisor 栈）接管全局流量，不动系统代理
  设置；协调器防回环：组网池、hub 端点 IP 与面板 IP 全部写入
  route_exclude_address，隧道端点永远走物理网络；DNS 经 route 规则
  hijack 进隧道。需要 daemon 以管理员/root 运行。生成的配置已用真实
  sing-box 1.13.5 `check` 验证（含系统代理模式配置）。
- **命令**：`register / login / status / daemon / connect / disconnect /
  reregister / logout / proxy / panel-url / node / version`。
- **节点选择**：默认自动——加入的每个组网入站（节点）都建隧道；
  `polaris-client node list` 看节点与实时状态（连接状态、与 hub 的握手
  延迟、对端数/直连数，daemon 每 5 秒落盘）；`node use <tag|id>` 把组网
  与远控流量钉到单个节点（其余待机，daemon 实时生效不用重启），
  `node auto` 恢复自动。远控会话走同一选择（R1 落地后生效）。
- **直连（C2）**：入站开启「允许直连」且面板下发了对端端点与点对点 PSK 时，
  daemon 每 5 秒读设备握手时间驱动状态机：探测期只接管对端 /32（靠最长
  前缀胜过 hub 的池路由）、握手持续新鲜 15 秒后升为直连并接管其宣告子网
  （子网从 hub peer 摘除）、握手变旧（>60 秒）立即降级回中继，探测失败按
  60→120→240→300 秒退避并轮换候选端点，三次失败标记「直连困难」（状态
  日志可见，仍按上限退避重试）。端点集合变化即重置探测。候选优先级：
  **同局域网候选第一**（对端 LAN 地址落在本机网卡网段内即同网，首轮就
  探、不等公网失败）、其次公网候选、再次其他 LAN 地址，失败按序轮换。
  NAT 类型不做反射探测——以直连握手结果为准，面板侧仍报 unknown。
  未真机验证。

- **登录**：`login --panel <面板地址>` 走浏览器授权流——客户端唤起系统
  浏览器打开面板授权页（登录态确认、核对公钥指纹），授权码经 loopback
  回跳（带 state 校验）或 `--paste` 粘贴回到客户端，换设备令牌落盘。
  账号密码从不经过客户端。需要面板包含授权流端点的版本（Polaris #724 起）；
  登记码 `register` 仍保留为兜底。
- **套餐与权益**：登录后客户端从面板拉取「我的套餐与权益」
  （`GET /wg-client/me`，需面板 Polaris #736 起）：套餐名/状态、流量
  用量与总量、到期时间、远程桌面权益。登录时拉一次、daemon 每
  5 分钟刷新，缓存在状态目录的 `me.json`；桌面应用账户页展示套餐
  与流量，远程桌面页在无权益时给出提示并禁用连接。权益的实际执行
  始终在面板侧（节点下发、会话创建都按授权过滤），客户端这份只是
  展示与交互门控；旧面板没有该端点时自动退化为不显示。
- **面板地址不写死**：**默认地址就是环境变量 `POLARIS_PANEL_URL` 的地址**
  ——部署时设一次，服务端更换改变量即可。`login/register` 与运行期操作
  统一按同一优先级取地址：`--panel` 显式参数 > 环境变量
  `POLARIS_PANEL_URL`（默认地址）> 本地存储地址 > 发布注入值。
  本地存储地址由客户端自己改：`polaris-client panel-url <地址>`，登记前
  就能设（自部署面板的用户先设成自己的地址再登录），登记后换地址
  （服务端迁移、同库搬家时令牌继续可用；换成另一台面板需重新登录）。
  发布注入值是最后兜底：发布工作流读取仓库变量
  `POLARIS_DEFAULT_PANEL_URL`（GitHub 仓库 Settings → Actions variables）
  经 ldflags 注入，变量未设则无此值。`status` 显示实际生效地址与来源。

- **节点选择与分流规则（代理页）**：准备 sing-box 配置时自动保证
  Clash API 可用（模板没配则注入 `127.0.0.1:19090` 并开启选择持久化，
  模板自带则沿用其端点，生效端点写进 `proxy-status.json`）。持久化
  走 `experimental.cache_file`；订阅模板若把旧版 `cache_file` /
  `store_selected` 等字段写在 `clash_api` 里（sing-box ≥1.8 启动即
  FATAL、代理崩溃循环），准备配置时自动迁移到 `experimental.cache_file`
  并剥掉旧字段。代理页
  「节点选择」据此列出节点组、切换出口、逐节点测速；「分流规则」
  维护本地规则表 `proxy-rules.json`（域名精确/后缀/关键字、IP 网段
  → 走代理/直连/拦截），daemon 在准备配置时把规则合并到订阅规则
  之前（DNS 劫持前导规则之后，目标出站不存在的规则跳过并记日志），
  规则文件一变代理自动重启生效。
- **远控设置同步与凭据设置**：daemon 每 15 秒重读 `rd-config.json`
  并把「允许被控/同意方式」同步到面板（变化即报、失败重试、5 分钟
  心跳），应用里开关后几秒生效，不再依赖 daemon 重启那一次上报；
  同意方式选无人值守密码/临时验证码时，本设备卡直接提供设置密码
  （存面板哈希）与生成 6 位验证码（10 分钟有效）的入口，状态行
  显示面板侧是否已设置。同步被面板拒绝时（如无人值守未先设密码的
  400）daemon 把原因写进 `rd-settings-status.json`，本设备卡直接
  显示「同步失败」行与面板原文，不再只躺在日志里；选无人值守而
  未设密码时应用当场提示先保存密码。
- **远控黑屏自诊断**：主控端会话监听不再在 active 后停表——面板
  关闭会话（同意超时 timeout、终止 terminated、结束、拒绝）时
  查看器显式报原因并退出黑屏，不再无限停在「正在建立画面」。
  被控端抓屏失败（ffmpeg 缺失、屏幕录制权限、编码器退出）经数据
  通道把原因回传主控并显示在画面上，ffmpeg 的 stderr 尾巴一并
  进日志与回传文本（数据通道后开也会补发，不再丢）；ffmpeg
  10 秒不出首帧会被看门狗杀掉并报错（无权限/不在 GUI 会话时
  avfoundation 会挂着不出帧也不报错），avfoundation 设备清单
  探不到屏幕时错误里带设备列表尾巴。查看器 15 秒无帧会区分
  「桥连接未完成 / 被控端无画面数据 / 收到数据解不出」给出
  提示。查远控日志用 `grep 'rd:'`（前缀是 `rd:`，不是
  remote）；Mac 被控宿主日志在 `/tmp/polaris-rd-agent.log`。
- **远控文件传输**：会话工具栏「发送文件」选本地文件发给对方
  （专用 file 数据通道，64KB 分块、每 1MB 回执、4MB 在途
  窗口，进度百分比显示）；对方落在状态目录 `downloads/`
  （文件名清洗防穿越、重名自动加序号），远控页「收到的
  文件」卡列最近记录。会话权限新增「文件」开关，关掉后
  对方发送会被拒绝并提示。字节只走组网隧道，不经面板。
- **Windows 防火墙自动放行**：daemon 启动时自查并添加
  入站允许规则（程序规则，覆盖远控握手 47920 与内网发现
  47921），用户无需手工配防火墙；已有规则不重复添加。
- **原生抓屏 P1（Windows DXGI）**：被控抓屏改走 DXGI
  Desktop Duplication（纯 syscall COM，无 cgo），BGRA 帧
  经管道喂现有 ffmpeg 编码；静态画面复用上一帧。原生
  初始化/运行失败自动回退 gdigrab，同一会话内完成。
  设计与分期见 docs/native-capture.md（P2 macOS
  ScreenCaptureKit、P3 进程内硬编未开工）。
- **安全桌面提示**（由用户会话 agent 探测上报，daemon 在 session 0 探不到）：Windows 被控进入 UAC/登录等安全
  桌面时抓屏为黑，被控端检测输入桌面名称并通知主控
  「画面暂停，操作完成后自动恢复」，回到默认桌面自动
  清除提示；远控页亦有静态说明。
- **命令通道**：应用的状态变更（代理模式/暂停/局域网
  分享/分流规则/节点钉住/OpenVPN 选择/远控配置与权限/
  断开被控会话/更新请求）经 daemon.sock 命令通道下发，
  daemon 写同一批状态文件后立即唤醒对应循环，不再等轮询
  （代理 3 秒、远控同步 15 秒、更新 10 秒）；daemon 不在
  时自动回落文件写入。鉴权为每启动随机令牌 cmd-token
  （unix 下 chown 给状态目录属主、0600），信任边界与状态
  文件本身一致。
- **远控多屏切换**：被控端枚举显示器（macOS avfoundation
  屏幕列表、Windows EnumDisplayMonitors、Linux xrandr），
  经状态通道报给主控；多于一块时会话工具栏出现「屏幕」
  选择器，切换即重启抓屏到该显示器（gdigrab 按偏移+尺寸、
  x11grab 按偏移、avfoundation 按索引），鼠标坐标自动加
  显示器原点偏移（Windows 注入改走虚拟桌面坐标系）。已知
  限制：macOS 副屏原点未知，副屏鼠标位置可能偏移，画面
  本身正确。
- **远控会话权限**：本设备卡「会话权限」两个开关——键鼠、
  剪贴板（默认都开，旧配置不受影响）。被控端在传输层强制
  执行：关掉键鼠后对方只能看画面，关掉剪贴板后剪贴板事件
  被丢弃；首次拦截会回传提示给主控。会话中修改约 15 秒内
  生效（daemon 监督环刷新）。
- **daemon 状态 socket**：daemon 在状态目录监听 `daemon.sock`
  （unix/AF_UNIX，只读），把组网/代理/内网发现/被控会话/套餐/
  更新等实时状态以 JSON 应答给桌面应用，应用快照优先用 socket
  数据（无轮询滞后、无半写读数），daemon 未运行或旧版时自动
  回落状态文件（文件照旧双写，CLI 不受影响）。设置页「后台
  服务」行显示 daemon 是否在线及版本。命令通道（开关/模式等）
  本轮仍走文件，后续再迁。
- **远控画质 QoS**：三档画质——流畅（1280 宽/15fps/900kbps）、
  均衡（1920/30/3Mbps）、清晰（1920/30/6Mbps，原固定参数）。
  默认「自动」：从清晰起步，被控端每 5 秒看媒体路径 RTT，
  连续 2 次 >250ms 降一档、连续 6 次 <80ms 升一档，档位
  切换间隔至少 20 秒（切换即重启 ffmpeg 编码，画面短暂
  停顿后以新参数出 IDR）。主控工具栏可手动锁定档位或切回
  自动。主控检测到已连接但码率归零（画面冻结）会自动请求
  关键帧（被控端重启编码出 IDR，最多每 10 秒一次）。
- **远控会话体验（参考 RustDesk）**：被控时远控页顶部横幅常显
  「正在被控制 · 设备 ID · 已持续时长」，可一键断开（daemon
  发布 `rd-host-sessions.json`，断开经请求文件 2 秒内生效并
  通知面板终止会话）；主控会话顶栏常显媒体路径延迟与码率
  （WebRTC stats）；临时验证码显示剩余有效期倒计时、有效期内
  按钮为「刷新验证码」；设备列表显示最近连接时间
  （`rd-recent.json` 本地记录）。
- **macOS 被控宿主（用户会话 LaunchAgent）**：抓屏/注入不在
  root LaunchDaemon 里跑——它没有 WindowServer 连接、不是 TCC
  授权主体，avfoundation 在那里不出帧（2026-12-20 真机：
  媒体连通、零画面包、黑屏）。被控宿主改为 per-user
  LaunchAgent（`com.cuijianzhuang.polaris-client.rd-agent`，
  登录自启，同一二进制 `rd-agent` 子命令）在控制台用户 GUI
  会话内抓屏（ffmpeg avfoundation）与注入（CGEvent），经状态
  目录 unix socket（令牌鉴权）把画面帧回传 daemon、接收键鼠
  事件。pkg postinstall 安装并在 gui 域拉起；应用内升级不重跑
  postinstall，daemon 在「允许被控」时自愈安装/拉起（每分钟
  探活一次），存量安装升级后自动迁移。没登录桌面时宿主不
  运行，主控会收到明确报错而不是黑屏。
- **Windows 被控宿主（用户会话 agent）**：同一结构——SYSTEM
  服务在 session 0，gdigrab 在那里抓到的是空白桌面、SendInput
  也进不了交互会话。daemon 在「允许被控」时把同一二进制
  `rd-agent` 拉进当前控制台会话（WTSQueryUserToken +
  CreateProcessAsUser，winsta0\default），agent 在用户会话内
  抓屏（ffmpeg gdigrab）与注入，经状态目录 unix socket
  （AF_UNIX，令牌鉴权）回传画面帧。存活以 socket 探活为准：
  注销后 agent 随会话退出，下一次探活自动在新登录会话重拉；
  无人登录时明确报错，登录界面被控不在 v1 范围。
- **主控查看器同源服务**：查看器页经应用
  自身 asset handler 同源服务（`/rd-viewer/`）——回环
  `http://127.0.0.1` iframe 在 macOS WKWebView 里被 ATS/混合
  内容拦下、页面根本不加载（2026-12-20 真机：壳报「查看器无
  响应」）；查看器 JS 错误回传壳并打 `rd: viewer` 日志，壳的
  20 秒无回状态看门狗从查看器打开时起算（此前从点连接起算，
  同意+拨号就能吃光预算误报）。
- **设备令牌被拒自愈与引导**：应用远控面板调用（连接/按 ID
  连接/主机列表/凭据设置）遇 401/吊销时先重读状态文件，令牌
  已轮换（别处重登）就用新令牌自动重试一次；仍被拒则弹中文
  引导「退出后重新登录本设备」而不是英文 `device token
  rejected`（2026-12-20 Mac 主控真机）。会话监听遇令牌被拒
  同样重建客户端，救不回显式报终态。应用与 daemon 统一用
  EffectivePanelURL 解析面板地址。
- **远控访问凭据**：主控端连接时可带无人值守密码或临时验证码——
  按 ID 连接卡与设备详情各有一个可选凭据框，值同时填入密码与
  验证码两个字段，面板只按对方的同意方式校验其一、忽略另一个。
- **组网节点自由选择**：组网页列出账号有权使用的全部入站节点，
  WireGuard 与 OpenVPN 并列（协议标、节点名、地址、实时状态），
  各自可切换使用中的节点；OpenVPN 选中时经设备令牌向面板取
  `.ovpn`（证书自动签发）存为命名配置并钉住，daemon 自动重连，
  不再需要手动导入；使用中的 OpenVPN 节点可一键停用（显式关闭
  状态，不回落到其他配置）。面板列表拉不到时回落本地状态卡。
- **更新按钮显隐**：设置页「应用内更新」行在启动、切入设置页、
  手动检查更新后与每 5 分钟（自动检查开启时）都会重查重画；
  此前只在启动时画一次，检查更新提示了新版本、「立即更新」
  按钮却被旧状态藏着。文案也不再出现「已是最新（旧版本号）」。
- **FFmpeg 抓屏内核**：远控抓屏依赖 ffmpeg，它和 sing-box 一样是
  受管内核——设置页内核列表有 FFmpeg 行（状态/版本/一键安装）；
  Windows/Linux 下载钉版 BtbN 静态构建（8.1.4，官方 checksums
  校验）到 `bin/`，macOS 走 Homebrew。没装时首次被控会话会自动
  下载（日志可见），不再是连上却黑屏。查找顺序：`bin/` → PATH →
  Homebrew 等固定目录。
- **枢纽端点解析兜底**：组网入站的枢纽地址是域名时，daemon 在下发
  wireguard 配置前自行解析（系统 DNS → 直查公共 DNS 223.5.5.5 /
  119.29.29.29 / 8.8.8.8 → 上次成功的缓存 IP），配置里写 IP 字面量。
  本地 DNS 解析不了枢纽域名时隧道照常建立（真机故障：Windows 机器
  的运营商 DNS 对枢纽域名返回 no such host，整份配置被 wireguard
  拒绝、隧道恒起不来）。
- **系统 DNS 集成（macOS）**：组网入站带 DNS 时，daemon 每 15 秒把
  各入站 DNS 的并集写进主网络服务（按默认路由网卡定位服务，
  networksetup 实现），首次写入前保存原设置，挂起/退出/无 DNS 时
  还原。Windows 由设备后端按隧道网卡 netsh 设置、不走此路；Linux
  发行版差异大，暂留渲染配置。
- **OpenVPN 接入**：`polaris-client ovpn set-profile <file.ovpn>` 存入
  用户中心签发的设备 profile 后，daemon 以外挂 openvpn 二进制监督连接
  （bin/ 或 PATH，无自动下载；缺失时日志明确提示）；`ovpn set-auth`
  存账密走 --auth-user-pass，remove 即断开。口径：OpenVPN 是组网的
  第二承载（仅服务端中继，设备互访需入站开启客户端互访）；入站若开
  了密码+TOTP，验证码 30 秒一变、无人值守请用纯证书 profile。
  **多配置切换**：profile 按名字存放在 `ovpn-profiles/<名字>.ovpn`
  （旧版单文件自动迁移为 `default`），`ovpn list / use <名字> /
  remove [名字]` 管理；桌面应用「代理」页有同样的配置列表、切换与
  粘贴导入。切换后 daemon 数秒内自动以新配置重连；账密文件各配置
  共用（VPN 账号是按用户而非按入站的）。WireGuard 组网的多入站
  切换在「组网」页：钉住一个入站后其余待命，不钉则全部连接。

- **自动更新（消费端）**：更新源为面板分发 feed
  （`GET /wg-client/client-update`，需面板开启客户端分发），面板
  无信息时自动回退到公开 GitHub Release（资产经 sha256sums.txt
  校验）。桌面应用设置页可「检查更新 / 立即更新」：应用把请求
  写入状态目录，后台服务下载校验后替换后台本体与应用本体
  （macOS 换 .app 包并自动重开应用、重启后台服务；Windows 由
  辅助脚本重启服务，新应用下次打开生效）。CLI `polaris-client update`
  按本机平台选资产、下载后按 SHA-256 与大小双重校验再替换
  本体（旧版留 `<exe>.old`，`update --rollback` 可回滚；`--check`
  只报告）。daemon 每 6 小时查一次 feed、有新版时在日志里提示一次
  （不自动安装）。面板返回 204（分发关/未同步）时视为无信息、不是错误。

- **NAT 反射探测**：daemon 启动后以 STUN（双服务器）分类 NAT
  （cone / symmetric / unknown），每 30 分钟刷新，填入端点上报的
  natType；直连决策仍以握手新鲜度为准，分类只作参考。
- **本地 Web 控制台（主窗口）**：`polaris-client ui` 在
  127.0.0.1:8797 起一个仅回环的控制台：三模块状态卡（组网/代理/
  OpenVPN）+ 全局暂停、代理模式切换、节点选择，动作写 daemon 已在
  监视的同一批标记文件；带 Host 头防 DNS rebinding。原生托盘未做
  （需引入原生工具链，另行立项）。
- **远程桌面 R1**：`rd config/hosts/connect/respond/sessions`
  全套：面板同意流（confirm 经 CLI 决策文件、凭据档面板校验后
  自动接受）；同意后主控直连被控隧道地址做 ECDH+HMAC 握手
  （双方 WG 身份密钥），WebRTC（pion）只走隧道地址 host 候选、
  无 STUN/TURN；输入/剪贴板走数据通道。**真抓屏与真注入已接**（Windows 与
  macOS 被控端）：抓屏走 ffmpeg 桌面捕获（Windows gdigrab /
  macOS avfoundation 自动探屏幕序号，编码优先 NVENC/QSV/AMF/
  VideoToolbox 硬编、回退 libx264，上限 1080p30），被控机需装
  ffmpeg 或把 ffmpeg 放进客户端 `bin/`；注入在 Windows 走
  SendInput、macOS 走 CGEvent（purego 直调，无 cgo），含鼠标
  绝对坐标、按键与组合键、剪贴板设值（`key` 事件按完整敲击
  执行）；主控 CLI 另有 `click <x> <y> [按钮]` 命令。macOS
  被控端需在系统设置里给被控宿主程序授予「屏幕录制」与
  「辅助功能」权限，否则抓屏报错、注入被系统静默丢弃。权限
  主体是用户会话 LaunchAgent 里的同一二进制
  `/usr/local/bin/polaris-client`（抓屏 ffmpeg 与注入都由它
  发起），不是桌面应用——给应用授权不起作用。宿主 agent 每
  15 秒在自身进程内探测两项授权并写 `rd-permissions.json`；开启
  「允许被控」且缺权限时，本设备卡显示缺项与应授权的二进制
  路径，并提供一键跳转系统设置「屏幕录制/辅助功能」页的按钮，
  授权后约 15 秒自动刷新消失。Windows 被控（gdigrab +
  SendInput，服务进程）无对应用户授权，握手监听走隧道网卡，
  不预期弹防火墙提示。
  Linux 被控端有 x11grab 抓屏、注入仍为日志；主控侧画面渲染
  （桌面应用内看被控屏幕）未做，文件传输只有面板侧方法与
  事件透出、无交互 UX。
- **安装包**：Release 另附 Linux .deb/.rpm（nfpm）、macOS .pkg
  （pkgbuild）、Windows 安装程序（Inno Setup），由 release 工作流
  的三个后续 job 构建上传。三个平台的安装包都同时装桌面应用
  （polaris-app，即定稿 UI）与 CLI/daemon：Windows 开始菜单与
  桌面快捷方式指向桌面应用（Web 控制台入口保留在程序组里）；
  macOS .pkg 把 PolarisClient.app 装到 /Applications、CLI 装到
  /usr/local/bin，并由 postinstall 注册 LaunchDaemon
  （com.cuijianzhuang.polaris-client，开机自启、状态目录指向当前
  控制台用户的 Application Support，与桌面应用共用登记状态）
  与被控宿主 LaunchAgent（com.cuijianzhuang.polaris-client.rd-agent，
  登录自启、gui 域）——
  桌面应用本身不跑数据面，没有 daemon 时组网/代理都不会连接；
  daemon 在未登记时等待登记出现、不再直接退出。卸载 daemon：
  `sudo launchctl bootout system/com.cuijianzhuang.polaris-client`
  并删除 /Library/LaunchDaemons 下的同名 plist；Linux amd64 的 .deb/.rpm 把 polaris-app 装到
  /usr/bin 并带应用菜单入口（arm64 暂只有 CLI，桌面应用仍可从
  Release 的独立 polaris-app 压缩包取）。
- **桌面应用（polaris-app）**：Wails v3 + 系统 WebView 实现，界面就是
  定稿的 Apple 美学原型本身（HTML/CSS/JS，浅色 + 深色双主题），
  Fyne 版因渲染精度不达标已弃用。与守护进程共用同一状态目录：
  六页（概览/组网/代理/远程桌面/账户/设置）覆盖状态总览、节点
  选择、代理模式切换、远控被控设置与待确认请求（界面点接受/
  拒绝）、可控设备一键连接（会话视图）、应用内直接登录（邮箱验证码 /
  账号密码，与用户中心同一套接口：登录后在会话内确认授权、换设备
  令牌，全程不开浏览器；GitHub / passkey 仍走浏览器授权）、登记码/
  退出登录；侧栏底部用户卡带用户菜单（账户详情/立即同步/检查
  更新/退出登录）；设置页含主题、关闭行为、更新与高级项。
  Release 另附 Windows zip、macOS .app、Linux tar.gz 三个桌面包。
- **系统托盘**：Wails v3 原生托盘（主进程内）：组网状态、打开主
  窗口、暂停/恢复、远控请求计数、退出；设置里「关闭窗口时隐藏
  到托盘」由启动时读取、经窗口关闭钩子实现。前端经 /api/call
  JSON 接口调用 Go（自研薄接口，不依赖 wails 绑定生成）。

未做（如实）：

- 远控抓屏/注入真机实现与文件传输 UX。
- Win/macOS 数据面的真机验证。

## 构建与使用

```sh
go build ./cmd/polaris-client

# 在用户中心「VPN 接入 → WireGuard 设备 → 自研客户端登记」生成登记码后：
polaris-client register --panel https://your-panel.example --code <登记码>
polaris-client status
sudo polaris-client daemon   # Linux 数据面需要 root / CAP_NET_ADMIN
```

开发/测试可用 `--config-dir <dir>` 把状态目录指到任意位置。

## 测试

```sh
go vet ./...
go test ./...   # 含按 C0 真实接口形状写的 fake 面板集成测试
```

- **内网发现（独立于面板）**：已登记的 daemon 每 10 秒在局域网广播
  一次存在宣告（UDP 47921，含设备 ID、设备名、账号与公钥指纹，不含
  任何秘密），并监听同类宣告，45 秒内听到的设备记入 `lan-peers.json`。
  桌面应用的远控设备列表会并入发现结果：面板列表里的设备被局域网
  听到即标「局域网」并按在线显示；面板不可达或设备不在面板列表时，
  局域网发现的设备也单独成行（连接仍走面板按 ID 发起，同意与权益
  门控不变）。CLI 可用 `polaris-client lan` 查看当前发现的设备。
  宣告经每安装一把的 Ed25519 密钥签名（`lan-sign-key`，0600），
  接收端首次见到即把设备 ID 与签名公钥钉住（`lan-pins.json`）：
  此后该设备的无签名宣告、或换钥冒充的宣告一律丢弃；钉子 24
  小时未见则让位新钥（重装场景）。旧版客户端的无签名宣告在
  设备被钉住前仍可被发现。
- **登录态热恢复**：daemon 构造时快照设备令牌、运行中不重读；监督层
  每 10 秒核对磁盘上的令牌——应用里重新登录（新令牌签发、旧令牌被
  吊销）后自动以新令牌重建 daemon，不再需要手工重启服务；令牌被
  吊销且没有新登录时停驻等待，并在代理状态里写明「请重新登录」；
  退出登录则回到等待登记状态。
