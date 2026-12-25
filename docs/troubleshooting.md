# 常见问题

先看 `sync` 的退出码与来源诊断，或查看 `serve` 日志。涉及误删风险时先关清理并
[备份](deployment.md#状态备份与恢复)。分享日志前移除凭证、完整媒体 URL 和私有路径。

## Token 未设置或无效

- **现象**：提示 `configured token environment variable is not set` 并退出 `2`；
  或已经发出请求却提示 `source root not readable as a directory`、HTTP 状态或 OpenList 应用错误（如 401、403）。
- **原因**：前者是运行进程未收到非空 token；后者可能是 token 错误、过期，或对该源目录权限不足。
  HTTP 200 也可能带有非成功的应用状态。
- **处理**：确认 `openlist.token_env` 填的是变量名，而不是 token。使用
  [Compose .env](deployment.md#compose-凭证)或 [systemd EnvironmentFile](deployment.md#systemd-常驻运行)
  注入，修改后重建容器或重启进程。确认 token 属于配置中的 OpenList 实例，且可读取所选源目录。
  用 `sync --dry-run` 复查，不要打印 token 或分享普通 `docker compose config` 输出。

## 容器连不上 OpenList

- **现象**：容器内提示源根不可读、`transport failure` 或 API 返回非预期页面，但宿主机访问正常。
- **原因**：容器内的 `127.0.0.1` 指向容器自己；示例名 `openlist` 没有接入同一网络就不能解析。
  宿主机的 OpenList 若仅监听回环，`host.docker.internal` 也无法访问。
- **处理**：宿主机服务用 `http://host.docker.internal:5244` 或容器可达的内网地址，
  确认监听地址和防火墙仅允许所需网段。若 OpenList 在其他容器，按[共享网络示例](deployment.md#连接-openlist-容器)
  接入现有网络，使用 OpenList 服务名和**容器端口**。反代场景检查 API 路径前缀，不手动附加 `/api`；
  分别核对生成器的 API 地址和 Jellyfin 的播放地址。

## 权限错误

- **现象**：报输出根、数据库或运行锁 `unavailable or unsafe`，或者同步无法写入。
- **原因**：运行身份与宿主目录权限不匹配，配置文件不可读、路径经过符号链接，
  或状态目录不可写。即使能读 SQLite 主库，写入仍需要创建 SQLite 附属文件。
- **处理**：用同一个普通账号运行，检查配置可读、祖先目录可遍历、输出与状态目录可写；
  Compose 使 `STRMGEN_UID`／`STRMGEN_GID` 匹配挂载权限。锁目录及锁文件须归运行 UID 所有，
  锁目录不能让组和其他账号写入。参见[挂载和权限](deployment.md#compose-挂载和权限)；
  不要用 `chmod -R 777` 或删除数据库来绕过问题。

## 锁忙

- **现象**：单次同步提示 `another sync is already running` 并退出 `1`，或定时日志出现 `busy-skip`。
- **原因**：另一轮同步或 dry-run 占用重叠的输出或 SQLite 存储范围，或者仍有旧版运行并持有全局排他锁。
- **处理**：等待当前轮结束，或先正常停止常驻进程再手动同步。定时运行会等下一次间隔。
  **不要删除锁文件**；文件存在不代表锁仍被持有。多个容器共享输出时须[共享同一把锁](deployment.md#多实例与共享锁)。

若提示 `active runtime lease is unreadable`，表示仍有实例持有无法识别的租约。为防止重叠写入，
本轮不会运行；`serve` 记为 `failure` 并在下一间隔重试，不退出。若持续出现，请检查共用同一锁目录的
进程及其版本，并等待持有者结束或正常停止它。不要手工删除或改写租约。

## STRM 播放失败

- **现象**：STRM 已生成，但 Jellyfin 扫不到或无法播放。
- **原因**：Jellyfin 没有读取输出、STRM 的稳定地址无法从 Jellyfin 网络访问、
  OpenList 挂载要求临时签名，或播放端不支持媒体格式。
- **处理**：先核对 Jellyfin 媒体库路径和只读挂载。再从 Jellyfin 所在网络访问 STRM 内的
  HTTP(S) 地址，检查 DNS、反代前缀、证书和下载权限。将 `openlist.public_url` 改为
  正确前缀，重启后执行正式同步，再让 Jellyfin 重扫。生成器不写签名 URL、不转码，
  API token 也不会随播放请求发送；不要用 token 或临时签名拼接播放地址。

## 清理不生效

- **现象**：远端删掉文件或移除扩展名，本地仍保留 STRM 或字幕。
- **原因**：清理未开启、仅跑了预览、该来源有失败或源根不可读、缺失轮数不足，
  或文件未归属／无法安全确认。关闭字幕功能会保留已下载字幕。
- **处理**：按[清理条件](configuration.md#清理)逐项检查。核对日志，排除列表、权限、
  缓存及冲突问题；等待足够多的完整成功正式轮和随后重核。确认数据库仍是原来的持久库，
  不手工改计数或删除状态库。如果丢失归属，先[恢复可信备份](deployment.md#状态备份与恢复)，
  不要试图让生成器自动认领旧文件。
