# Netmie 固定版本补丁

本目录保留 `github.com/xtls/xray-core` 的完整模块源码，来源版本为
`v1.260327.1-0.20260901045710-cd4ce973e9f6`，通过根目录 `go.mod` 的本地 replace 使用。
保留上游 LICENSE；不直接修改 Go 模块缓存，也不依赖构建时联网打补丁。

## 健康状态快照（2026-09-28）

`app/observatory/observer.go` 的 `GetObservation` 在 `statusLock` 内通过
`proto.Clone` 深拷贝整个结果。列表、节点对象及 protobuf 字段都不与内部状态共享，
防止 `updateStatusForResult` / `clearRemovedOutbounds` 与 leastPing 路由或 RPC 消费者竞态。
并发探测仍然开启，探测周期及节点选择策略不变。

新增 `observer_snapshot_test.go` 验证快照独立性，以及更新、删节点、读快照并发执行。
修复前独立性测试失败，修复后与原有真实内核自动切换测试一起通过 race 检测。

在 netmie 根目录运行：

```sh
go test -race github.com/xtls/xray-core/app/observatory ./client/internal/v2ray -count=1
```

升级上游时应确认等效修复已合入，保留回归测试；确认后可移除此本地 replace。
