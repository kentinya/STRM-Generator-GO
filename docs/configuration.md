# 配置参考

从[本机示例](../config.example.yaml)或 [Compose 示例](../deploy/config.example.yaml)开始。
首次安装见 [README 的最小配置](../README.md#最小配置)。YAML 不接受未知字段；
配置无效时命令以退出码 `2` 结束。`serve` 只在启动时读配置和环境变量，不热加载；
修改后重启进程，Compose 见[应用配置变更](deployment.md#应用配置变更)。

## 完整配置表

| YAML 字段 | 默认值 | 用法 |
|---|---|---|
| `openlist.api_url` | 必填 | 生成器访问的 OpenList 前缀。程序追加 `/api/fs/list`、`/api/fs/get`。 |
| `openlist.public_url` | 必填 | Jellyfin 可访问的 OpenList 前缀。程序追加 `/d/` 与编码后的媒体路径；启用字幕时生成器也必须能访问。 |
| `openlist.token_env` | 必填 | 保存 API token 的**环境变量名**，示例为 `OPENLIST_TOKEN`。不在 YAML 中填写 token 值，预览也需要 token。 |
| `sources` | 必填，至少一项 | 每项映射一个 OpenList 目录到一个专用本地输出根。 |
| `sources[].remote` | 必填 | 以 `/` 开头的 OpenList 目录，例如 `/Movies`，不是文件路径或 URL。允许 `/`；不接受内部空段、`.`、`..`、反斜杠或控制字符，路径最多 4096 字节。 |
| `sources[].output` | 必填 | 对应的本地输出根；源内目录层级保留。输出根不得相同或互相包含，不得经过符号链接。 |
| `database.path` | 必填 | 持久保存归属的 SQLite 文件。数据库及附属文件必须在输出根之外，不使用符号链接。 |
| `sync.interval_minutes` | `60` | 十进制整数分钟。`serve` 启动即运行，之后从每轮结束起等待该间隔；必须大于 0 且能安全换算为时长。`sync` 不调度，可填 `0`。 |
| `sync.directory_workers` | `4` | 并行处理目录的工作数，范围 `1–32`。 |
| `sync.atomic_write` | `true` | 原子写入；不能关闭。 |
| `sync.skip_unchanged` | `true` | 跳过未变化的 STRM；不能关闭。 |
| `sync.mirror` | `true` | 仅用于清理配置校验；`false` 禁止 `cleanup.enabled: true`，不切换同步模式。 |
| `sync.media_extensions` | [内置 11 项](#媒体扩展名) | 所有来源共用的媒体后缀列表。显式设置会替换默认值。 |
| `sync.subtitles.enabled` | `false` | 补下载[外挂字幕](#外挂字幕)。 |
| `sync.subtitles.extensions` | `.srt`、`.ass`、`.ssa`、`.vtt` | 显式列表须为上述白名单的非空子集，格式同媒体后缀；启用字幕时不得与媒体后缀重叠。 |
| `sync.subtitles.download_interval_seconds` | `1` | 同轮字幕下载尝试之间的最小开始间隔。接受有限整数或小数，最低 `0.5` 秒，不接受带引号的数字或 `null`。自 v1.3.1 可用。 |
| `sync.subtitles.use_http2` | `false` | 字幕下载默认仅用 HTTP/1.1；显式布尔值 `true` 允许 HTTPS 协商 HTTP/2，仍可回退到 HTTP/1.1。只影响字幕下载（含重定向），不影响 API、通知及播放。自 v1.3.1 可用。 |
| `cleanup.enabled` | `false` | 开启[清理](#清理)，同时要求 `sync.mirror: true`。 |
| `cleanup.missing_confirmations` | `3` | 删除前必须已提交的完整成功缺失轮数，最低 `3`。 |
| `notifications.telegram.enabled` | `false` | 开启 [Telegram 通知](#telegram-通知)。 |
| `notifications.telegram.instance_name` | `STRM Generator` | 通知标题里的实例名，须为非空单行字符串且不含控制字符。 |
| `notifications.telegram.bot_token_env` | `TELEGRAM_BOT_TOKEN` | 存放 Bot Token 的环境变量名。 |
| `notifications.telegram.chat_id_env` | `TELEGRAM_CHAT_ID` | 存放目标 Chat ID 的环境变量名。 |
| `notifications.telegram.policy` | `all` | 选值见[发送策略](#telegram-通知)。 |

两个 URL 都必须使用 HTTP(S) 并含主机名，可带反代路径前缀，但不要加 `/api` 或 `/d/`；
不填用户信息、查询参数或片段。两者可以用不同主机名，但应指向同一 OpenList 实例的同一目录树。
STRM 中只写稳定地址，不会写 API token 或临时签名。多源不能把同名媒体映射到同一个文件；
同目录的 `Movie.mkv` 和 `Movie.mp4` 同时入选时也会冲突。

本地相对路径以**进程启动工作目录**为基准，不是 YAML 所在目录。
环境变量名由 ASCII 字母、数字和下划线组成，不能以数字开头。凭证写法见
[Compose](deployment.md#compose-凭证)和 [systemd](deployment.md#systemd-常驻运行)。

## 媒体扩展名

省略 `sync.media_extensions` 时使用内置列表：
`.mkv`、`.mp4`、`.m4v`、`.avi`、`.mov`、`.wmv`、`.webm`、`.ts`、`.m2ts`、`.mpg`、`.mpeg`。
例如，只生成 MKV、MP4 和 FLAC 的链接：

```yaml
sync:
  media_extensions: [".mkv", ".mp4", ".flac"]
```

显式配置必须是非空字符串列表，不能用 `null`、空项或非字符串。后缀可带一个前导点，
其余只允许 ASCII 字母和数字；首尾空白、大小写和重复项会规范化。不支持路径、通配符、
多段后缀或 `.strm`。只匹配最后一个后缀，例如 `.mp4` 匹配 `Movie.MP4`，不匹配
`Movie.mp4.bak`；目录不按后缀过滤。入选不代表 Jellyfin 一定能播放该格式。

**缩小列表可能清理已有输出**：移除后缀（包括改回默认列表）后，已归属文件即使远端还在，
也会按[清理规则](#清理)计缺失。重新入选且源文件可读时会清零保留，已删除的输出可以重新生成。

## 外挂字幕

在现有 `sync` 段下加入（已有 `subtitles` 段则修改，不要重复定义）：

```yaml
sync:
  subtitles:
    enabled: true
    extensions: [".srt", ".ass", ".ssa", ".vtt"]
```

- **补缺，不覆盖**：每轮只为至少有一个可用 STRM 的目录补字幕（本轮新建、更新，或确认归属且未变化）。
  同目录只处理一次，字幕原名和字节不变，已有同名普通文件不覆盖。遇到符号链接等冲突会保留并报错。
- **下载条件**：使用稳定 `/d/` 地址，不带 API token。生成器必须能直接访问，临时签名不适用。
  同轮跨目录和来源共用间隔，失败请求也计入，同时最多下载一份；限额和取消机制见[架构](architecture.md#外挂字幕接入)。
  对请求频率敏感的服务建议保留默认间隔或调大。
- **失败与预览**：下载失败或本地冲突使该来源本轮不完整，暂停其清理和计数推进；
  已成功发布的文件保留，后续轮重试缺件。`--dry-run` 预览，不发字幕内容请求、不等待下载间隔。
- **Jellyfin 关联**：`Movie.zh.srt` 这类和 `Movie.strm` 匹配的名称可由 Jellyfin 自动关联。
  任意命名的字幕也会原样复制，但不保证被识别成外部字幕轨。
- **归属与关闭**：只有生成器成功发布且登记的字幕才可[清理](#清理)。
  只要远端字幕仍可读且入选，即使同目录最后一个 STRM 被清理，字幕也会保留。
  关闭字幕功能会保留已有字幕和原计数，不新增计数或删除。字幕相关选项即使在关闭时也会校验。

`sync` 摘要中，`subtitle_downloaded`、`subtitle_skipped`、`subtitle_failed`、`subtitle_deleted`、
`subtitle_reclaimed` 分别统计下载、已有跳过、失败、删除、归属回收。dry-run 的
`subtitle_downloaded` 和 `subtitle_candidates` 分别是预计下载和可清理候选数。

## 清理

**默认关闭。** 关闭清理只需设置 `cleanup.enabled: false` 或省略该字段；此时 `sync.mirror`
取 `true` 或 `false` 的同步行为相同，包括 STRM 的生成和更新、以及已启用的字幕下载。
`sync.mirror: false` 只防止误开启清理：与 `cleanup.enabled: true` 同时设置会报配置错误，
而不是静默关闭清理。

开启清理时，保持 `sync.mirror` 为默认的 `true`，并设置 `cleanup.enabled: true`。
开启前先[备份](deployment.md#状态备份与恢复)，核对来源、输出和扩展名列表，再用 `sync --dry-run` 预览。
清理遵循以下规则：

1. **可靠归属**：只处理 SQLite 已登记、远端路径可精确确认、在输出根内且通过类型检查的 STRM 或字幕。
   不自动认领、覆盖或删除未归属文件（包括丢库留下的文件）；移除来源配置不会清扫其历史归属。
2. **源根可读**：本轮必须成功读取源根且确认是目录，否则冻结缺失。源根可读时，目标 Get 未读到就算缺失：
   权限、驱动、缓存等异常也可能造成相同结果。明确的类型冲突保留；被当前后缀列表排除也可计缺失。
3. **完整轮累计**：每个文件每个完整成功轮最多加一次。来源的列表不完整、本地必要处理失败，
   或整轮取消，均不会推进相应缺失计数。dry-run 不改输出、原数据库、轮次或计数，不为删除提供证据。
4. **删除前复核**：达到已提交阈值（至少三轮）后，后续正式轮再次确认源端资格、归属和本地安全才删除。
   文件重新可读且仍入选时清零；仅关闭清理时不再累加，已确认出现仍可清零。
   删除文件或确认文件已不在后，仅沿该路径移除空父目录，保留输出根和非空目录，不补扫历史空目录。

完整条件见[需求](requirements.md#完整轮与缺失确认)。若远端或权限状态不稳定，先关闭清理再排查。

`sync`（含 `--dry-run`）与 `serve` 的 CLI 摘要用 `invalid_names=` 单列因路径映射校验
而跳过的入选媒体／启用的入选字幕条目。仅有扩展名的媒体文件（如 `.mkv`）也计入此项，
不会生成 `.strm`。这不是扩展名过滤或轮次错误，不会单独冻结清理。

## Telegram 通知

先向 Bot 发起私聊，或把 Bot 加入目标群组并授予发消息权限。在现有配置中加入：

```yaml
notifications:
  telegram:
    enabled: true
    instance_name: "家庭媒体"
    policy: "change_or_error"
```

按[凭证示例](deployment.md#compose-凭证)提供 `TELEGRAM_BOT_TOKEN` 和 `TELEGRAM_CHAT_ID`；
二进制也可放进 [EnvironmentFile](deployment.md#systemd-常驻运行)。自定义环境变量名时，容器也须显式透传对应名称。

| 策略 | 发送时机 |
|---|---|
| `all` | 每轮完成后发送。 |
| `change_or_error` | 有 STRM 新增、更新、实际删除、归属回收、已提交缺失计数变化，或同步／初始化失败。 |
| `error` | 同步失败或初始化失败（在通知已启用后）。 |

摘要汇总所有来源，分列 STRM 和字幕统计。Telegram 的「扩展名过滤」只计两份有效后缀列表都不匹配的非目录条目，
与字幕开关无关，和 CLI 的 `filtered=` 不同。「非法名称跳过」单列各来源的 `invalid_names=` 合计，不显示原名。
仅有非法名称跳过而无变化或错误时，选用 `all` 才会收到该轮摘要。文件明细及清理进度只列 STRM；明细多时附文本清单。
凭证缺失、通知发送失败只记脱敏警告，不影响同步；dry-run、锁忙和取消不发通知。
若 `TMPDIR` 指向输出根内，或无法安全验证临时清单目录在所有输出根之外，则不创建清单，
按原发送策略降级为不含明细的摘要，不影响同步。
消息与附件不包含 token、Chat ID、媒体 URL 或私有绝对路径。[格式与限额](architecture.md#通知旁路)。
