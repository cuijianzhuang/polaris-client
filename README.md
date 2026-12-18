# polaris-client

Polaris 的官方统一桌面客户端（设计：Polaris 仓 `docs/design/polaris-client-plan.md`）：
一个登录、三项能力——代理、组网、远程桌面，共用同一套身份、令牌与套餐权益。

## 当前状态：F0 地基 + C1 组网（中继模式）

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
  全部设备宣告子网；全隧道 = `0.0.0.0/0`）。**运行时目前只有 Linux**
  （netlink 配址/路由）；Windows/macOS 可构建、渲染配置，但数据面会明确
  报错，不假装已连接。DNS 下发已随配置保存，但尚未写入系统解析器。
- **命令**：`register / status / daemon / connect / disconnect /
  reregister / logout / version`。

未做（如实）：

- `login`（浏览器授权流）：面板侧还没有授权码端点（缺口在面板，
  见 remote-desktop 设计 §4），命令会明确报错退出；先用登记码。
- C2：NAT 探测、打洞直连与直连↔中继状态机（本批一律中继）。
- PX（代理模块）、RD（远程桌面模块）、托盘与主窗口 UI、自动更新与
  安装包分发：按统一规划的路线图在后续批次。
- Windows/macOS 的数据面 applier。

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
