# Repository Guidelines

## 项目结构与模块组织
`netmie` 是一个以 Go 为主的单仓库，核心由 CLI、守护进程和配套网络服务组成：
- `client/`：CLI 命令、守护进程、平台集成、内部运行时模块和 `testdata`。
- `management/`、`signal/`、`relay/`、`proxy/`：后端服务及相关支撑模块。
- `shared/`、`util/`：跨模块复用的基础库。
- `proxy/web/`：基于 Vite + React 的前端资源。
- `assets/`、`docs/`、`infrastructure_files/`、`release_files/`：静态资源、文档、部署模板和发布产物。

新增代码应尽量放在所属模块附近，避免无必要地扩展 `shared/`。

## 构建、测试与开发命令
- `go build -o ./netmie ./client`：构建主 CLI 二进制。
- `go test ./...`：运行全部 Go 测试。
- `go test ./client/cmd/...`：只跑某个子模块测试。
- `go test -run TestName ./path/to/pkg`：执行单个测试。
- `make lint`：仅检查改动文件，适合提交前使用。
- `make lint-all`：检查整个仓库，与 CI 更接近。
- `make setup-hooks`：启用 `.githooks/pre-push`。
- `./dev-install.sh`：重建并重装本地守护进程。
- `./cleanup.sh`：清理残留进程和文件。
- `proxy/web/` 下可用：`npm run dev`、`npm run build`、`npm run lint`。

## 代码风格与命名约定
Go 代码遵循 `gofmt` 风格，使用制表符缩进。用户偏好语言是中文，因此与用户沟通优先使用中文；代码、标识符、文件名和注释保持英文。包名与文件名使用小写；测试文件使用 `_test.go` 后缀。命令相关文件延续现有命名方式，如 `vconfig_add.go`、`vstatus.go`、`geo_update.go`。最终以 `golangci-lint` 结果为准。

## 测试要求
测试应与被测包放在一起，优先使用表驱动测试，适用于命令、配置解析和协议处理逻辑。尽量复用已有 `testdata/`、mock 和辅助测试工具，例如 `client/cmd/testutil_test.go`。提交前至少运行相关包测试，并执行 `make lint`。

## 提交与 Pull Request 规范
仓库历史采用 Conventional Commits 风格，常见前缀包括 `feat:`、`fix:`、`refactor:`。提交标题应简短、直接，例如 `fix: parse encrypted config response`。PR 应包含：
- 变更摘要；
- 关联任务或 issue；
- 测试与 lint 结果；
- 若修改 `proxy/web`，附上必要截图。

## 仓库特定说明
保持 CLI 与守护进程边界清晰：命令逻辑放在 `client/cmd/`，RPC 处理放在 `client/server/`，V2Ray/Xray 运行时逻辑放在 `client/internal/v2ray/`。涉及守护进程行为变更时，优先检查 CLI 参数、gRPC 协议和配置落盘路径是否同步更新。
