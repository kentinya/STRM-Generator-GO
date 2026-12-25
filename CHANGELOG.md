# 版本记录

以下版本对应 [GitHub 发布标签](https://github.com/kentinya/STRM-Generator-GO/tags)。

## 升级前必读

先[停服务并备份配置、输出和完整状态目录](docs/deployment.md#状态备份与恢复)，再替换
二进制或镜像。保留原数据库、输出映射和共享锁；不要用新包的示例覆盖原配置，也不要删库升级。
先 `sync --dry-run`，确认后再恢复正式同步；Compose 见[应用配置变更](docs/deployment.md#应用配置变更)。

- v1.3.3 可沿用 v1.3.2 的配置、数据库和共享锁目录，不需要迁移。与旧版混跑时，
  仍保留旧版全局互斥；只有新版实例之间能按范围并行。
- v1.3.2 可沿用 v1.3.1 的配置和数据库，不需要迁移。v1.3.1 同样兼容 v1.3.0。
- 从 v1.2.1 升级到 v1.3.0 或更新版本，首次正式同步会把状态库迁移到 schema 3，
  保留原有归属、路径、完整轮次和缺失计数。dry-run 可读取迁移前后的数据库，但不会执行迁移。
  回退到 v1.2.1 时，必须停服务并恢复升级前的成套备份；该版本不能打开 schema 3 的库。

## [v1.3.3](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.3.3) — 2026-12-25

- 无法映射的媒体文件名和字幕名只跳过对应条目，不再阻断来源提交完整轮次或推进清理。
- 输出和 SQLite 文件均不重叠的实例可以并行；重叠或与旧版混跑时仍互斥。
- 稳定轮次不再逐文件重复写入未变化的 SQLite 归属记录；真实的缺失清零仍及时持久化。
- `hash_info` 缺少 SHA-1 时回退读取历史 `hashinfo`；通知临时清单不再写入输出树。
- 更新 Go 至 1.27.5、Alpine 至 3.25，并启用 Dependabot。
- 重整安装、配置和故障排查文档，增加 Compose 和 systemd 持久化凭证示例。
- Compose 快速开始优先拉取 Docker Hub 镜像，保留本地构建备选方式。
- 镜像自动发布只更新 `main` 的 `latest` 和 Release 同名版本标签，不再发布逐提交标签。
- 本机示例改用 OpenList 常用端口 5244，输出与 SQLite 分别置于 `./data/output/` 和 `./data/state/`。
  这不改变现有配置或运行规则。

## [v1.3.2](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.3.2) — 2026-12-25

- 清理归属文件时，顺带移除该路径上的空父目录。保留输出根和非空目录，不补扫历史空目录。

## [v1.3.1](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.3.1) — 2026-11-23

- 字幕下载新增可配置间隔；默认使用 HTTP/1.1，支持显式允许 HTTPS 协商 HTTP/2。
- Telegram 摘要分列 STRM、字幕和扩展名过滤统计；CLI 的过滤统计口径不变。

## [v1.3.0](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.3.0) — 2026-11-20

- 新增可选的按目录补下载外挂字幕，保留原名与字节，不覆盖既有文件。
  已归属字幕可按完整轮计数清理，dry-run 可预览下载和清理；旧配置默认不启用字幕。

## [v1.2.1](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.2.1) — 2026-11-12

- Telegram 通知改用 HTML 排版，加上图标和可展开明细，保留超量文本清单。不需要改配置。

## [v1.2.0](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.2.0) — 2026-11-12

- 新增可选的 Telegram 运行摘要、文件变化和已提交清理进度。默认关闭，兼容 v1.1.0 配置。

## [v1.1.0](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.1.0) — 2026-10-26

- 新增自定义媒体扩展名；不配置则沿用默认列表。被排除的已归属输出可进入正常清理流程。

## [v1.0.0](https://github.com/kentinya/STRM-Generator-GO/releases/tag/v1.0.0) — 2026-10-22

- 首次发布 Linux amd64／arm64 二进制，提供目录镜像、增量 STRM 生成、安全清理、预览和定时同步。
