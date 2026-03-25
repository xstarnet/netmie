# CLAUDE.md

本文件为 Claude Code (claude.ai/code) 在本仓库中工作时提供指导。

## 语言

与用户交流时使用**中文**。代码、变量名、注释保持英文。

## 项目概述

Netmie 是基于 NetBird 的 P2P VPN 方案，集成了 V2Ray (xray-core) 代理功能。主要功能：
- 连接 NetBird P2P VPN 网络（基于 WireGuard）
- 本地运行 V2Ray 代理（HTTP 端点）
- 通过统一的 CLI 和守护进程管理两项服务

项目使用 Go 语言开发，CLI 与守护进程之间通过 gRPC 通信。

## 构建与开发命令

### 构建
```bash
# 构建客户端二进制
go build -o ./netmie ./client

# 交叉编译
./build.sh linux amd64

# 部署到远端服务器
./deploy.sh aliyun

# 安装并重启守护进程（开发环境）
# 此脚本会自动停止并移除现有服务后重新安装
./dev-install.sh
```

### 测试
```bash
# 运行所有测试
go test ./...

# 运行指定包的测试
go test ./client/cmd/...

# 运行单个测试
go test -run TestName ./path/to/package
```

### Lint
```bash
# 仅 lint 修改过的文件（快速，用于 pre-push）
make lint

# Lint 整个代码库（较慢，与 CI 一致）
make lint-all

# 本地安装 linter
make lint-install

# 设置 git hooks 以自动在 pre-push 时 lint
make setup-hooks
```

### 清理
```bash
# 清理所有进程和残留文件
./cleanup.sh
```

## 架构

### 顶层设计

系统包含三个主要组件：

1. **CLI 客户端** (`client/cmd/`) - 用户交互的命令行界面
2. **守护进程服务** (`client/server/`) - 管理 NetBird 和 V2Ray 的后台服务
3. **V2Ray 引擎** (`client/internal/v2ray/`) - V2Ray 代理管理

### 通信流程

```
CLI 命令 (vup, vdown, vstatus, vconfig, update)
    ↓
gRPC over Unix Socket (/var/run/netbird.sock)
    ↓
守护进程 (以 root 运行)
    ↓
V2Ray 引擎 / NetBird 引擎
```

### 核心模块

**CLI 命令** (`client/cmd/`)
- `vup.go` - 启动 V2Ray 代理（传递配置源信息给 daemon）
- `vdown.go` - 停止 V2Ray 代理
- `vstatus.go` - 查看 V2Ray 状态
- `vconfig.go` - V2Ray 配置管理（父命令）+ 共享辅助函数
- `vconfig_add.go` - 添加代理 URL（分享链接、订阅、加密 API）
- `vconfig_ls.go` - 列出所有已保存的 URL
- `vconfig_use.go` - 按索引切换活跃 URL
- `vconfig_remove.go` - 按索引删除 URL
- `vconfig_route.go` - 设置路由模式（auto/all）
- `vconfig_geo.go` - 管理 geo 数据（update 子命令）
- `geo_update.go` - 手动更新 geoip/geosite 数据（顶层命令）
- `update.go` - 自动更新客户端二进制（Linux，下载+替换+重装服务）
- `up.go`, `down.go`, `status.go` - NetBird 对应命令
- `root.go` - 根命令和 gRPC 连接工具

**守护进程** (`client/server/server.go`)
- 实现 gRPC 服务方法，包含 V2Ray RPC 处理器
- `VUp()` - 启动 V2Ray 引擎；encrypted 类型先重新拉取配置，启动后开 1h 定时刷新
- `VDown()` - 停止 V2Ray 引擎和配置刷新定时器
- `VStatus()` - 返回 V2Ray 状态和配置版本
- `VConfig()` - 更新 V2Ray 配置
- `startConfigRefresh()` / `refreshConfig()` - 定时刷新 encrypted 配置，检测 outbound 地址变化后自动重启
- 使用独立的 mutex 管理 NetBird 和 V2Ray 引擎

**V2Ray 引擎** (`client/internal/v2ray/`)
- `engine.go` - 核心引擎，生命周期管理 (Start, Stop, GetStatus)
- `config.go` - 配置管理（加载、验证、更新）
- `xray_wrapper.go` - 封装 xray-core 库，直接传入原始 JSON
- `config_fix.go` - 修复常见 JSON 类型问题（如端口字符串转数字）
- `shareurl.go` - 分享链接解析入口和 ProfileItem 定义
- `shareurl_vless.go` / `shareurl_vmess.go` / `shareurl_trojan.go` / `shareurl_ss.go` - 各协议解析器
- `shareurl_convert.go` - ProfileItem 转 xray-core JSON 配置
- `subscription.go` - 订阅链接获取与解析
- `encrypted_config.go` - 加密 API 配置的下载、解密、合并（CLI 和 daemon 共用）
- `outbound_diff.go` - 提取 outbound 地址并比较差异（用于定时刷新）
- `vconfig_store.go` - 持久化 URL 列表和设置（`~/.netmie/vconfig-store.json`）
- `geodata.go` - 统一的 GeoIP/GeoSite 数据管理（带下载进度显示）
- `router.go` - 路由配置
- `tun.go`, `tun_linux.go`, `tun_darwin.go`, `tun_windows.go` - TUN 接口支持

**iOS SDK** (`client/ios/NetmieSDK/`)
- `client.go` - iOS 客户端封装
- `v2ray_config.go` - V2Ray 配置管理，支持分享链接、订阅和加密配置

### gRPC 协议

守护进程暴露 `DaemonService`，包含 V2Ray 相关 RPC 方法：
- `VUp(VUpRequest) -> VUpResponse` - 启动 V2Ray
- `VDown(VDownRequest) -> VDownResponse` - 停止 V2Ray
- `VStatus(VStatusRequest) -> VStatusResponse` - 获取状态和配置版本
- `VConfig(VConfigRequest) -> VConfigResponse` - 更新配置

`VUpRequest` 包含字段：`routeMode`、`configSourceURL`、`configSourceType`、`inboundHost`、`inboundPort`

协议定义在 `client/proto/daemon.proto`。

## 配置

### V2Ray 配置
- 默认路径: `~/.netmie/v2ray-config.json`（用户模式）或 `/etc/netmie/v2ray-config.json`（守护进程模式）
- 格式: 标准 xray-core JSON 配置
- 支持入站 (HTTP) 和出站 (VMess, VLESS, Trojan, Shadowsocks)
- 配置由守护进程加载并在启动前验证
- 守护进程日志: `/var/log/netbird/client.log`

### VConfig Store
- 路径: `~/.netmie/vconfig-store.json`
- 存储 URL 列表、活跃索引、路由模式、host/port
- URL 类型: `share`（分享链接）、`subscription`（订阅）、`encrypted`（加密 API）
- 订阅类型失败时自动 fallback 到 encrypted 并修正存储的类型

### 守护进程 Socket
- Unix socket 路径: `/var/run/netbird.sock`
- 用于 CLI 与守护进程通信
- 守护进程需要 root 权限

## 重要实现细节

### V2Ray 生命周期
1. CLI 发送 `VUp` RPC 到守护进程（包含配置源 URL、类型、路由模式）
2. 守护进程获取 `v2rayMutex` 锁
3. 如果配置源类型是 `encrypted`，先从 URL 重新拉取最新配置
4. 守护进程从配置路径加载配置
5. 检查 geo 数据是否可用，设置 `XRAY_LOCATION_ASSET` 环境变量
6. 如果 geo 数据不可用，剥离 geo 相关路由规则以避免 xray-core 报错
7. 使用原始 JSON 创建并启动 xray-core（保留所有字段如 realitySettings 等）
8. 启动成功后，后台通过本地代理下载 geo 数据
9. 如果是 encrypted 类型，启动 1 小时定时刷新（检测 outbound 地址变化后自动重启 xray）

### 配置定时刷新（encrypted 类型）
- `startConfigRefresh()` 启动 1 小时间隔的定时器
- `refreshConfig()` 拉取新配置 → `OutboundAddressesChanged()` 比对 outbound 地址 → 变了就写入磁盘并 stop+start xray-core
- `VDown` 时通过 `stopConfigRefresh()` 停止定时器
- xray-core 不支持热更新配置，必须重启

### 配置更新
- `VConfig` RPC 接受临时配置文件的绝对路径
- 守护进程读取并验证配置
- 守护进程将验证后的配置写入 `/etc/netmie/v2ray-config.json`
- 如果 V2Ray 正在运行，会用新配置重启
- 配置版本用于状态上报

### 配置结构
- 使用原始 JSON (`rawJSON []byte`) 传递给 xray-core，避免 Go 结构体序列化丢失字段
- `FixConfigJSON()` 集中处理常见类型问题（端口字符串转数字、去重标签等）
- 参见 `client/internal/v2ray/config.go` 和 `config_fix.go`

### 分享链接与订阅

`vconfig add` 命令支持多种输入格式：
```bash
# 分享链接（直接解析）
netmie vconfig add "vless://uuid@server:443?security=reality&..."
netmie vconfig add "vmess://base64..."
netmie vconfig add "trojan://password@server:443?..."
netmie vconfig add "ss://base64@server:port#remarks"

# 订阅链接（获取节点列表）
netmie vconfig add "https://subscribe.example.com/sub" --node 2
netmie vconfig add "https://subscribe.example.com/sub" --all  # 所有节点 + balancer

# 加密 API
netmie vconfig add "https://api.example.com/v2ray/outbounds"
```

管理命令：
```bash
netmie vconfig ls                # 列出所有 URL
netmie vconfig use <index>       # 切换活跃 URL
netmie vconfig remove <index>    # 删除 URL
netmie vconfig route <auto|all>  # 设置路由模式
netmie vconfig geo update        # 更新 geo 数据
```

解析流程: 分享链接 → `ProfileItem` → xray-core JSON 配置

### 自动更新
```bash
netmie update  # 下载最新版本，替换二进制，重装服务（Linux）
```
- 从 `https://www.miemie.tech/netmie/release/netbird-{os}-{arch}.gz` 下载
- 使用 `os.Rename` 原子替换避免 "text file busy"
- 自动 stop → uninstall → install → start 服务

### 错误处理
- 守护进程返回带描述信息的 gRPC 错误
- CLI 显示用户友好的错误消息
- 守护进程日志: `/var/log/netbird/client.log`（不是 journalctl）
- 常见错误:
  - "cannot unmarshal string into...port" - 端口类型不匹配，由 `FixConfigJSON()` 自动修复
  - "failed to load v2ray config" - 无效 JSON 或 xray-core 兼容性问题
  - "config file not found" - 检查配置文件是否存在

## 测试模式

- 单元测试使用 `_test.go` 后缀
- Mock 实现用于测试（参见 `mock.go` 文件）
- `client/cmd/` 中有 CLI 命令的集成测试
- `testutil_test.go` 提供通用测试工具

## Lint 配置

项目使用 golangci-lint，规则定义在 `.golangci.yaml`：
- 启用的 linter: errcheck, gosec, govet, staticcheck, revive 等
- 排除生成代码和特定路径
- Pre-push hook 运行 `make lint` 检查修改文件

## 常见开发任务

### 添加新的 V2Ray 命令
1. 在 `client/cmd/` 创建新文件（如 `vnewcmd.go`）
2. 定义 cobra 命令，通过 gRPC 调用守护进程
3. 在 `client/proto/daemon.proto` 添加 RPC 方法
4. 在 `client/server/server.go` 实现处理器
5. 推送前运行 `make lint`

### V2Ray 配置管理 (vconfig)

`vconfig` 命令支持三种配置来源：

**1. 分享链接**
直接解析 vless://, vmess://, trojan://, ss:// 格式的链接并转换为 xray-core 配置。

**2. 订阅链接**
获取 base64 编码的节点列表，使用 `--node` 参数选择节点（默认第 0 个），或 `--all` 使用所有节点 + leastPing balancer。

**3. 加密 API**

配置步骤：
1. 生成加密密钥（一次性）：
   ```bash
   go run ./tools/generate-key/main.go
   ```
2. 将密钥复制到 `client/cmd/encryption_key.txt`
3. 重新构建客户端（密钥在编译时嵌入）
4. 与服务端共享密钥

服务端响应格式（gateway `/api/v1/v2ray/outbounds`）：
```json
{
  "data": "base64-encoded-encrypted-config",
  "encrypted": true
}
```

**安全说明：**
- 加密密钥在编译时嵌入二进制（base64 编码）
- `encryption_key.txt` 在 `.gitignore` 中，不会提交到 git
- AES-256-GCM 提供机密性和完整性保护
- 每次加密使用随机 nonce

### 调试 V2Ray 问题
```bash
# 检查守护进程状态
sudo systemctl status netbird

# 查看守护进程日志
sudo tail -f /var/log/netbird/client.log

# 过滤 V2Ray 相关日志
sudo grep -i v2ray /var/log/netbird/client.log

# 过滤配置刷新日志
sudo grep -i "refresh" /var/log/netbird/client.log

# 通过 CLI 检查 V2Ray 状态
netmie vstatus

# 查看配置
cat /etc/netmie/v2ray-config.json

# 查看 vconfig store
cat ~/.netmie/vconfig-store.json

# 检查端口占用
netstat -tlnp | grep 10808
```

### 修改 V2Ray 引擎
- 修改 `client/internal/v2ray/engine.go` 会影响所有 V2Ray 操作
- 确保使用 mutex 保证线程安全
- 同时测试 proxy 和 TUN 模式
- 如需要，更新 `EngineStatus` 枚举

## 依赖

- Go 1.25+
- xtls/xray-core（作为依赖导入）
- gRPC 和 Protocol Buffers
- Linux: iproute2, iptables/nftables
- macOS/Windows: 无额外系统依赖

## 平台相关代码

- `client/firewall/` - 平台相关防火墙规则 (Linux iptables/nftables, Windows USP filter)
- `client/internal/v2ray/tun_*.go` - 各平台 TUN 接口实现
- `client/cmd/debug_*.go` - 平台相关调试命令
- `client/cmd/update.go` - Linux 自动更新（Windows/Darwin 使用 `update_supported.go`）
- `client/server/state_*.go` - 平台相关状态管理

## systemd 相关

- `service install` 生成的 unit 文件自动包含 `HOME` 环境变量
- 这确保 daemon 中 `os.UserHomeDir()` 正常工作（systemd 默认不设 HOME）
- 修改 service 配置后需要重新 `service uninstall && service install`
