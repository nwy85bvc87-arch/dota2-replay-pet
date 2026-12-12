# 测试

在 Windows x64 上使用 Go 1.25 或更新版本运行 `go test ./...`。默认测试使用合成的比赛资料、HTTP 响应和模型数据，覆盖录像查询、下载续传、AI 评分与点评、凭据隔离和报告输出。

可在交互式 Windows 桌面设置 `DOTA_PET_NATIVE` 指定临时输出目录，再运行 `go test -run TestNative ./...` 检查桌宠窗口、托盘和全屏行为。端到端录像或模型测试通过对应的 `DOTA_PET_LIVE_*`、`DOTA_PET_JOB_*` 和 `DOTA_PET_NATIVE_RESULT` 参数从本机取得数据。运行产生的录像、截图、缓存及日志请保存在仓库外。
