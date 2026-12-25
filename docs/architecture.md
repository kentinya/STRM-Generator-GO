# 架构

## 概览

生成器提供单次同步、预览和常驻调度，以目录对账维护本地 STRM；字幕和通知是
可选功能。[配置参考](configuration.md)面向使用者，本页说明模块职责与实现约束，
业务规则统一见[需求](requirements.md)。

## 自定义扩展名接入

`internal/config` 以原始 YAML 节点严格解析并规范化 `sync.media_extensions`，
区分省略与显式 null；输入规则见[需求 R-13](requirements.md#自定义扩展名)。
`cmd/strmgen` 在 `config.Load` 后一次构建 `pathmap.MediaSet` 并放入 `roundDeps`，
三个命令入口的每轮装配都用它；运行中的 `serve` 不热加载。

`pathmap.MediaSet` 按最后后缀做纯匹配，按实例持有且不修改共享默认集合；
零值回落默认项，保持既有内部调用兼容。`reconciler` 用同一集合筛选目录候选，
同名映射冲突只在当前入选候选之间判定。

`Syncer.currentTarget` 统一计数、实际删除与 dry-run 预览的资格判定。
它复用 `Confirmer.Confirm` 的源根／精确目标 Get 与路径／深度校验，再叠加当前扩展名集合，
不改变远端缺失语义。排除的普通文件即使 Get 成功也进入原计数流程；
目标 Get 的明确类型冲突仍保留，恢复入选则回到原 Get 规则。
归属、完整轮、输出边界及删除前 regular STRM 检查继续使用现有机制。

## 外挂字幕接入

`internal/config` 以与媒体扩展名相同的原始 YAML 节点机制解析 `sync.subtitles`：
整段或 `enabled` 省略保持关闭，`extensions` 只能取四项白名单子集，开启时与媒体列表
查重，错误在准备输出／数据库前以退出码 2 返回脱敏字段名。
`download_interval_seconds` 由专用标量类型解析，只接受有限整数或小数，下限 0.5 秒，
拒绝 NaN、无穷、字符串、布尔、null、容器和时长溢出；`use_http2` 只接受显式 YAML
布尔。两个新字段即使字幕关闭也被校验。三个命令入口在
`config.Load` 后一次构建字幕扩展集并放入 `roundDeps`，运行中的 `serve` 不热加载。

`reconciler` 在每轮 `handleDirectory` 内判定目录资格：本轮至少一个视频 STRM 新建、
更新或确认为有效归属的未变化文件，且该动作的归属登记已完成；已发生的文件动作仍按
实际结果计数，但未完成归属的目录不取得字幕下载资格。合格目录按同一份列表逐个补缺，字幕相对路径由
`pathmap.SubtitleRelative` 用与视频相同的段校验拼接源内相对目录与原名；已归属字幕
的出现观察独立于目录资格。`internal/openlist.SubtitleDownloader` 以
`pathmap.StableURL` 构造 `/d/` 地址执行无凭证 GET，实行 30 秒预算、5 次重定向与
8 MiB 上限，HTML／JSON 错误页与截断响应分类为失败。预算从实际请求开始，包含重定向和读取响应。
每轮在 `runRound` 构造一个共享的 `SubtitleDownloader`，其内部下载节流器以单调时间和实际
开始时间保证相邻字幕下载尝试至少间隔配置秒数（首份立即、慢下载不额外等待、空闲
不突发、失败也占用间隔），等待可被轮次取消，不计入 30 秒预算；字幕客户端使用独立
transport，协议集合显式配置，默认仅允许 HTTP/1（TLS ALPN 不提供 h2），显式
`use_http2: true` 才允许 HTTPS 协商 HTTP/2 并保留 HTTP/1.1 回退；轮次结束后释放
空闲连接，不触碰共享默认 transport。`LocalFS.PublishSubtitle` 复用
同目录临时写入、`Link` 无覆盖原子发布与父目录同步顺序，失败清理本次临时文件。
发布成功后按 `storage.FileSubtitle` 登记归属；下载、本地处理或安全冲突使该来源
本轮不完整并冻结清理与计数推进，`FactSink` 事实流继续只携带 STRM 事件。

清理共用 `currentTarget`／`confirmMissing`／`deleteCandidate`／`previewCleanup`：
归属行按 `file_type` 决定查重用的扩展名列表，字幕行随功能开关决定是否参与判定；
排除扩展名、类型冲突保留、源根门槛、阈值与删除前重核与 STRM 完全一致。清理关闭而
字幕开启时，`confirmSubtitlePresence` 用精确 Get 保持出现清零路径。SQLite schema
v3 事务式新增 `file_type` 列（缺省 0＝STRM），旧库升级保留全部既有事实，只读
`--dry-run` 对升级前后的库都以 STRM 读取缺列库。

## 模块与数据流

```text
CLI / YAML / env
      |
      v
scheduler -> 单轮互斥 -> reconciler -> openlist (list/get, bounded HTTP)
                            |   |
                            |   +-> pathmap (本地相对路径 / 稳定 URL)
                            |   +-> strm (解析 / 序列化 / 比较)
                            |   +-> LocalFS / securepath (原子发布 / 恢复 / 删除)
                            +-----> storage (归属 / 路径 / 成功轮次 / 缺失次数)
```

| 模块 | 职责 |
|---|---|
| `cmd/strmgen` | CLI、配置与依赖装配、信号取消、摘要与脱敏诊断 |
| `internal/config` | 严格 YAML、扩展名列表、环境变量名、URL、路径、输出根重叠及清理／调度配置校验 |
| `internal/openlist` | 有界 HTTP、list/get、分页完整性、可选元数据；`Confirmer` 执行源根／目标 Get 判定与扩展名资格查询；`SubtitleDownloader` 执行有界稳定 `/d/` 字幕下载 |
| `internal/pathmap` | 本地路径映射（媒体换后缀、字幕保原名）、实例级扩展名匹配与稳定 `/d/` URL 逐段编码，保持纯函数 |
| `internal/strm` | V1 解析、序列化与 URL → SHA-1 → Size 比较，保持纯函数 |
| `internal/storage` | SQLite 最小归属（含文件类型）、精确路径、成功轮次与缺失计数；不保存媒体指纹 |
| `internal/reconciler` | 有界目录对账、归属／冲突、完整轮提交、清理资格，以及 LocalFS 发布／恢复／删除 |
| `internal/notify` | 可选通知旁路：事实格式化、STRM／字幕分类统计、单个临时清单与官方 Bot API 传输；不依赖 reconciler／storage |
| `internal/securepath` | Linux 目录句柄与相对操作，限制输出及数据库路径边界 |
| `internal/scheduler` | 首轮立即执行、单 timer、busy-skip、失败后继续与取消；复用同一同步入口 |

协议和路径函数不执行网络、文件写入或数据库操作。文件 I/O 位于
`reconciler.LocalFS`／`securepath`，由 Reconciler 协调；`strm` 不负责原子替换。

## 对账与持久化

OpenList 列表全部使用 `refresh:false`。目录工作池、队列、响应与数据库枚举有界：
每目录累计最多 10,000 项／2 MiB 名称字节，待排队目录最多 10,000 个，
每源诊断最多 100 条。完整对象不会一次加载全库，也不创建每文件 goroutine。
OpenList 服务端可能先加载整个目录，这不构成客户端内存或吞吐承诺。

STRM 是 URL／SHA-1／Size 的比较来源；SQLite 只保存归属和对账事实。
旧库保留归属，历史成功轮不追认为缺失证据；未知精确远端映射通过后续观察补齐，
无法补齐时保留并报告，不猜扩展名或自动认领。

`storage` 把完整成功轮与缺失计数一起提交。清理只消费已提交的资格，并重核源根、
当前目标 Get、可靠归属、精确映射、输出边界与本地普通文件类型。
观察到目标时，仅在已有缺失证据的情况下写库清零；归属映射、类型和缺失状态均未变化时，
不更新归属行。稳定轮次仍提交成功轮；真正的出现清零不推迟到该提交，归属新增也仍在
文件成功发布后持久化。SQLite 的日志与同步设置不因此调整。
配置与操作提示见[清理](configuration.md#清理)，准确业务边界见[需求](requirements.md#完整轮与缺失确认)。

## 通知旁路

`internal/notify` 是可选旁路：`cmd/strmgen` 在启动时装配配置与凭证，把实现
`reconciler.FactSink`（及暂存／提交／丢弃扩展）的适配器传入每轮同步；
`reconciler`／`storage` 只提供结构化操作与提交事实（实际发布／更新／删除／归属回收、
有界批次内捕获的已提交缺失计数前后值及清零窗口），不依赖 Telegram。缺失计数推进
在原提交事务窗口内暂存，提交成功后才确认为有效进度，事务失败即丢弃。
`internal/notify` 按发生顺序流式追加单个 0700 目录／0600 文件的
临时清单，渲染中文摘要并经官方 HTTPS Bot API 在锁与本地资源释放后串行发送。
创建前检查候选目录（系统临时目录或 `TMPDIR` 下）与所有配置输出根是否重叠；
重叠或无法安全验证时不创建清单。
`RunInfo` 同时携带 STRM 计数、字幕计数与解析后的字幕开关：摘要把
「STRM」与「字幕」统计分别成段，字幕关闭时显示固定闭注；「🔎 扩展名过滤」单独显示
一次，只统计同时不匹配两份有效配置列表的非目录条目，由 `handleDirectory` 按最后
扩展名不区分大小写计算。CLI 的 `filtered=` 统计未匹配媒体列表的非目录条目。
「🚫 非法名称跳过」紧接过滤计数单列，在报告可用时汇总各来源的 `InvalidNames`，不传入原名或改变发送策略。
事件流、附件与缺失进度只承载 STRM 事实，正文说明其范围。正文最多预览 20 条文件事件；
超量使用单个 UTF-8 纯文本清单（最多 8 MiB，超限明确标明不完整）。
摘要使用 `parse_mode=HTML`，展示层只生成受控的粗体标题、路径
`<code>` 与 6 条事件起的单个 `<blockquote expandable>`，固定图标区分结果、统计与
清理阶段；5 条以内直接展示；来源诊断和明细不完整警示留在折叠块外。完整待发送 HTML 连标签和实体
计入 3500 UTF-16 code units，动态内容先做控制／换行／双向字符转义再做 HTML 实体
转义。附件仍是原纯文本清单，不混入 HTML。一轮共享 30 秒预算、无重试、响应有界、
拒绝重定向。收集或发送失败只降级通知（创建失败时明示进度未知；写入失败保留已知
事件并标明不完整），不改变文件操作、归属、计数、退出码与调度；临时产物在轮结束、
失败与取消时尽力清理，不新增任何持久通知状态。

## 文件写入与恢复

正常部署由生成器单写，消费者只读。多个生成器共享固定的 `/tmp/strmgen-locks` 命名空间，
不随配置、TMPDIR 或环境变量切换；共享输出或状态的容器必须挂同一宿主锁目录并使用一致
UID／GID。一轮在短时准入锁内比较全部输出和 SQLite 主库／附属文件的范围，通过后持有一份
由 flock 保护的整轮租约。比较以目录设备／inode 和相对路径段定位现有或尚未创建的范围，
路径段在租约中仅保存摘要；可解析租约的范围相交才返回忙，网络和文件对账在准入锁外运行。
若活跃租约的范围无法读取或校验，本轮必须拒绝写入，但 `serve` 将其视为可重试失败；
锁目录、属主或文件类型等锁资源安全检查失败仍为致命错误。租约继续使用原有 JSON 数组格式。
租约关闭或进程退出即释放，由后续准入分批回收失效记录；新版以共享方式持有旧版的
`sync.lock`，与旧版的排他锁继续互斥。

首次发布使用同目录临时文件和不覆盖 link；已拥有文件更新使用双哈希确定性暂存名与
`RENAME_EXCHANGE`；删除通过绑定目录句柄执行相对 unlink，并同步父目录。
清理文件后仅沿其路径向上执行相对 rmdir（不包含输出根），每次成功后同步被修改的父目录，
遇到非空目录即停止。归属在目录清理完成后才回收，以便本地失败或中断后重核并继续清理。
文件操作与 SQLite commit 不是同一事务；必要 I/O 或 DB 失败不提交完整轮。

恢复沿用 `LocalFS.Recover`：每次目录枚举独立打开游标，按 128 项分批读取，
最多保留两个匹配名。可靠归属、唯一可识别 regular 暂存和有效内容依据允许正常中断后收敛，
目录同步失败必须传播；未知、歧义或未归属对象保留。首次发布后尚未登记归属的文件仍是冲突。
不承诺无损抵御绕过单写者／锁边界的外部写入，详见[需求 SW-1..SW-6](requirements.md#本地写者与最终一致性边界sw2026-10-18-a-澄清修订)。

`dry-run` 不修改 STRM、原数据库、轮次或计数，也不迁移旧库；读取 WAL 库时可在
数据库父目录建立私有只读快照，正常退出清理。预览仍需取得共享锁，可能创建锁目录和锁文件。
异常残留与备份规则见[部署说明](deployment.md#状态备份与恢复)。

## 调度、部署与依赖

`serve` 首轮立即同步，此后从每轮结束开始等待[配置的间隔](configuration.md#完整配置表)。
单 timer 不积压 tick 或重入；锁忙报告 busy-skip，普通单轮失败后继续。
SIGINT／SIGTERM 取消当前轮、不提交不完整轮并释放锁，以非零结果退出。
调度状态不持久化，重启沿用既有归属与轮次。

[Dockerfile](../Dockerfile) 固定基础镜像 digest，在构建平台用 CGO=0 交叉编译
Linux amd64／arm64 静态二进制，并校验 Go 模块依赖。运行镜像仅含运行基础层、CA
证书、非特权账号和二进制，不含源码、测试夹具、真实配置或输出。
[Compose](../deploy/compose.yaml) 注入运行时凭证，独立挂载只读配置、输出、状态和锁。
根文件系统只读，容器私有 `/tmp` 是有界 tmpfs（64 MiB），不承载持久状态；其中的
锁目录单独以 bind mount 挂载。STRM 写入暂存于输出树，SQLite 只读快照位于状态目录，
通知临时清单位于系统临时目录。容器丢弃 capabilities、禁用提权并设内存及进程上限。
使用方法见[部署说明](deployment.md)。

依赖固定为 `gopkg.in/yaml.v3 v3.0.1` 和 `modernc.org/sqlite v1.60.1`，
版本见 `go.mod`／`go.sum`。产品使用 CGO=0，race 检查使用固定 Zig C 工具链，
后者不是运行依赖。准确工具与外部输入身份见[来源](architecture.md#固定外部输入)。

## 外部链路边界

生成器仅维护自有 STRM，不下载媒体补算哈希、不运行 ffprobe、不调用插件内部接口或
修改 Jellyfin 数据库。Jellyfin 扫描与插件原生检查由管理员分别安排；
播放、代理和权限加固不在生成器的职责范围。外部版本边界见[兼容性](requirements.md#协议与兼容)，
验证范围见[开发流程](development-workflow.md#测试入口)。

## 固定外部输入

版本与摘要以 [dev/environment-spec.json](../dev/environment-spec.json) 为准：

| 输入 | 身份与来源 |
|---|---|
| 配套插件 | `kentinya/jellyfin-strm-probe@2afc6517fda5a7b4170ebea625619a552c47dabc`；[reader](https://github.com/kentinya/jellyfin-strm-probe/blob/2afc6517fda5a7b4170ebea625619a552c47dabc/src/Jellyfin.Plugin.StrmProbeOptimizer/Services/StrmManifestReader.cs)、[决策器](https://github.com/kentinya/jellyfin-strm-probe/blob/2afc6517fda5a7b4170ebea625619a552c47dabc/src/Jellyfin.Plugin.StrmProbeOptimizer/Services/ProbeDecisionService.cs) |
| OpenList | `OpenListTeam/OpenList@3b28270a4066ea52943a69ecddd850d83f7e8bdc`；[fsread.go](https://github.com/OpenListTeam/OpenList/blob/3b28270a4066ea52943a69ecddd850d83f7e8bdc/server/handles/fsread.go)、[object.go](https://github.com/OpenListTeam/OpenList/blob/3b28270a4066ea52943a69ecddd850d83f7e8bdc/internal/model/object.go)；固定隔离镜像 v4.2.7，digest 见集成驱动 |
| Go／C 工具链 | Go 1.27.5，官方工具链模块 ZIP；Zig 0.14.1 仅用于 race／CGO。下载源与 SHA-256 见环境规范 |
| 容器基础镜像 | Docker Official Images：`golang:1.27.5` 构建，`alpine:3.25` 准备阶段及运行层；多架构摘要见 [Dockerfile](../Dockerfile) |

固定源码对照不保证任意新版本兼容；包身份须与实际安装／加载文件核对。
升级输入时显式更新规范与相关验证，不复用不匹配的旧结论。
