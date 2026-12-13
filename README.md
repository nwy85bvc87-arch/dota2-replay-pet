# Dota 2 录像分析(大肥鱼桌宠版) 3.0

一个 Windows 桌宠式的 Dota 2 复盘工具。提交比赛编号或官方录像链接后，鲸鱼娘会下载并在本机解析录像，根据比赛数据给己方五名玩家生成 AI 评分和点评，再用像素抓娃娃机揭晓结果。

## 下载与使用

1. 前往 [GitHub Releases](https://github.com/nwy85bvc87-arch/dota2-replay-pet/releases/latest)，下载 `Dota2-ReplayPet-3.0.1-Windows-x64.zip`。
2. 解压后运行 `Dota2-ReplayPet-3.0.1.exe`。支持 Windows 10/11 x64，无需安装或管理员权限。
3. 首次使用时填写数字好友码或 SteamID64、比赛编号和自己的 AI API 密钥。可在设置中选择 DeepSeek 或其他 OpenAI 兼容服务。
4. 将鼠标移到桌宠上输入比赛编号或录像链接，也可右键打开最近公开比赛和上次结算。选择「收起到任务栏」后，点击通知区域里的鲸鱼娘笑脸即可唤回。

## 数据与隐私

程序通过 OpenDota 查询公开比赛，从官方 CDN 下载可用录像并在本机解析。录像过期、上游服务异常或比赛数据未公开时，可能无法完成复盘。

生成点评时，必要的比赛统计和事件摘要发送到你配置的 AI 服务。API 密钥由你自行填写，保存在本机 Windows 凭据管理器。公开版使用独立的设置与缓存目录 `%LOCALAPPDATA%\DotaReplayPet3Public`。

这是 Dota 2 社区同人项目。游戏图标和商标归原权利人所有，第三方许可与音效署名见压缩包中的 `Licenses` 目录。

## 从源码构建

在 Windows x64 上使用 Go 1.25 或更新版本与 PowerShell。进入仓库目录后运行下面的命令。

```powershell
go test ./...
powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1
```

便携 ZIP 生成在 `dist`。默认构建使用公开版的独立本机设置与凭据。测试方法见 [TESTING.md](TESTING.md)，资源来源与生成方法见 [ASSETS.md](ASSETS.md)。
