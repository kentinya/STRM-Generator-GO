# 部署与恢复

初次安装见 [README](../README.md#快速开始)，升级前见[版本记录与备份步骤](../CHANGELOG.md#升级前必读)。
以下 Compose 命令在仓库根目录执行。生成器不会启动或修改 OpenList、Jellyfin 服务。

## 使用已发布镜像

公开镜像为 [riververtex/strm-generator-go](https://hub.docker.com/r/riververtex/strm-generator-go/tags)，
提供 Linux amd64／arm64。自动发布只写两类标签：

- 推送 `main`：[镜像工作流](../.github/workflows/docker-publish.yml)更新 `latest`。
- 推送版本标签（如 `v1.4.0`）：[Release 工作流](../.github/workflows/release.yml)先发布
  二进制与校验文件，再发布同名镜像标签。版本发布不会更新 `latest`，也不会生成 `sha-…` 标签。

优先用与 [GitHub Release](https://github.com/kentinya/STRM-Generator-GO/releases) 相同的标签；
`latest` 跟随 `main`，不代表最新 Release。旧版 `v1.3.2` 没有同名镜像标签；
如需继续使用该版，可用已发布的 `sha-<v1.3.2 对应提交 SHA>` 镜像。
升级时先备份，再替换 `deploy/.env` 中的 `STRMGEN_IMAGE`，拉取镜像并[重建容器](#应用配置变更)。
版本镜像未发布时可用该版本源码[本地构建](#构建)。

## 构建

使用仓库的 [Dockerfile](../Dockerfile)。需要 Docker 和 Buildx；首次构建通常需要联网下载
基础镜像和依赖。若需与某个 Release 一致，先取得该 Git 标签对应的源码再构建。
构建完成后把 `deploy/.env` 中的 `STRMGEN_IMAGE` 改为 `strmgen:local`，跳过 `pull`，
其余步骤沿用 [README](../README.md#docker-compose)。构建技术细节见[架构](architecture.md#调度部署与依赖)。

```bash
docker buildx build --load --tag strmgen:local .
```

如需为另一架构构建，例如导出 arm64 OCI 镜像：

```bash
mkdir -p artifacts/build/oci
docker buildx build --platform linux/arm64 \
  --output type=oci,dest=artifacts/build/oci/strmgen-arm64.oci.tar .
```

## Compose 凭证

[README](../README.md#docker-compose)中的 `--env-file deploy/.env` 明确指定读取
`deploy/.env`，不用依赖当前目录下自动找到的 `.env`。该文件应为当前账号可读写
（例如 `chmod 600 deploy/.env`），不要提交、发到聊天或烘焙进镜像。
在编辑器中填写，不要把真实凭证直接写进命令历史。以下值仅为占位：

```dotenv
OPENLIST_TOKEN='替换为 OpenList API token'
# 仅在配置启用 Telegram 后填写：
# TELEGRAM_BOT_TOKEN='替换为 Bot Token'
# TELEGRAM_CHAT_ID='替换为目标 Chat ID'
```

[Compose](../deploy/compose.yaml)将这三个名称透传到容器的运行环境。
如果当前 shell 已导出同名变量，它优先于 `.env`；改用文件前请确认没有旧值覆盖。
普通 `docker compose config`、`config --environment` 或容器检查输出可能暴露凭证，
不要将这类输出用作日志；仅验证 Compose 配置可用 `docker compose --env-file deploy/.env -f deploy/compose.yaml config --quiet`。
若必须分享渲染配置，请用无真实凭证的环境和占位文件，并在分享前复查输出。

## Compose 挂载和权限

| 环境变量 | 默认的宿主机路径／值 | 容器用途 |
|---|---|---|
| `STRMGEN_CONFIG` | `deploy/config.yaml` | 只读挂载到 `/etc/strmgen/config.yaml`。 |
| `STRMGEN_OUTPUT` | `deploy/data/output/` | 挂载到 `/output`；让 Jellyfin 只读使用宿主机输出。 |
| `STRMGEN_STATE` | `deploy/data/state/` | 挂载到 `/state`；持久保存 SQLite 与附属文件。 |
| `STRMGEN_LOCK_DIR` | `deploy/data/locks/` | 挂载到固定的 `/tmp/strmgen-locks`。 |
| `STRMGEN_UID`／`STRMGEN_GID` | `10001:10001` | 运行身份；快速开始改用创建挂载目录的当前用户。 |

覆盖挂载路径时建议使用宿主机绝对路径；默认相对挂载以 Compose 文件所在目录为基准。
启动前创建目录，确保配置是可读文件，输出、状态和锁目录对运行身份可写，
所有路径祖先可遍历且不经过符号链接。锁目录与锁文件必须归运行 UID 所有，
锁目录不能由组或其他用户写入。不要用 root 或放宽所有权限来解决权限问题。

### 连接 OpenList 容器

若 `api_url` 使用 `http://openlist:5244`，两个容器必须能在同一 Docker 网络上
通过 `openlist` 这个名称找到 OpenList。若 OpenList 在另一个 Compose 项目中，
可新建只供本项目使用的 `deploy/compose.network.local.yaml`（示例中的网络名需替换为实际存在的网络）：

```yaml
services:
  strmgen:
    networks: [openlist-net]
networks:
  openlist-net:
    external: true
    name: openlist_default
```

之后每条 Compose 命令都在 `-f deploy/compose.yaml` 后加
`-f deploy/compose.network.local.yaml`。使用 OpenList 在该网络上的服务名与容器端口，
而非通过宿主机映射后的端口；不要把本项目当成 OpenList 的部署工具。
如果已有产物，先阅读[来源映射与归属](#状态备份与恢复)，不要直接换 API 地址后继续同步。

### 应用配置变更

配置和凭证在进程启动时读取。编辑配置／`.env` 或更换镜像后，应用修改：

```bash
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --force-recreate
```

镜像默认以 `serve` 常驻；可按 [README](../README.md#docker-compose)覆盖命令来预览。
普通同步失败后常驻进程会等下一轮；首次初始化错误可能直接退出。Compose 配置的
停止宽限期为 60 秒，让程序取消当前轮、释放锁。不完整轮不会变成新的缺失证据。

## systemd 常驻运行

适用于使用预编译二进制且系统运行 systemd 的 Linux 主机。以下路径可自行替换：
准备非特权账号 `strmgen`（若未创建，可执行 `sudo useradd --system --user-group strmgen`），
在 `/opt/strmgen` 安装二进制和配置，确保该账号可读配置、可执行程序、可写 `/opt/strmgen/data`。
如用 README 的相对路径，下面的 `WorkingDirectory` 会让数据落在该目录下。
如果已经用普通账号试跑，建议在服务单元里沿用该账号和组，避免与[锁目录的属主](#多实例与共享锁)不一致。
必须换账号时，先停止所有共用这把锁的生成器，确认锁目录及锁文件确属本程序且没有符号链接，
再把它们与数据目录的属主调整为新运行账号。

创建由 root 拥有、权限 `0600` 的 `/etc/strmgen.env`，例如
`sudo install -m 600 /dev/null /etc/strmgen.env`（**仅首次创建**，不要覆盖已有凭证），
再用 `sudoedit /etc/strmgen.env` 填入：

```ini
OPENLIST_TOKEN='替换为 OpenList API token'
# 启用 Telegram 时亦可填写 TELEGRAM_BOT_TOKEN、TELEGRAM_CHAT_ID。
```

保存以下内容到 `/etc/systemd/system/strmgen.service`：

```ini
[Unit]
Description=STRM Generator Go
Wants=network-online.target
After=network-online.target

[Service]
User=strmgen
Group=strmgen
WorkingDirectory=/opt/strmgen
EnvironmentFile=/etc/strmgen.env
ExecStart=/opt/strmgen/strmgen serve --config /opt/strmgen/config.yaml
Restart=on-failure
RestartSec=10s
TimeoutStopSec=60s

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now strmgen
sudo journalctl -u strmgen -f
```

修改 YAML 或凭证后用 `sudo systemctl restart strmgen` 生效；修改服务单元时先
`daemon-reload`。停止用 `sudo systemctl stop strmgen`；程序收到停止信号按取消结束，
返回非零，日志可出现 `cancelled`。如要与常驻服务共用数据做手动同步，使用同一运行身份。

## 状态备份与恢复

- **备份成套数据**：先停止所有使用该输出和数据库的生成器，再一起备份配置、输出目录和完整
  状态目录（包括存在的 `-wal`、`-shm`、`-journal`）。凭证文件单独安全保管。
- **恢复可信备份**：保持原 API 地址、源目录与本地输出映射；更换其中任一项可能被视为新来源，
  即使新 API 地址指向同一 OpenList，也可能与已有文件发生归属冲突。只改播放用的 `public_url` 不改变来源归属。
  数据库丢失时不会自动认领已有文件。优先成套恢复；无法恢复时可用一个新的空输出目录和独立状态库重新生成，
  保留旧文件另行人工核对。
- **不要盲删残留**：进程可能运行时，不手工删除锁文件或 SQLite 附属文件。正常中断后可以重试，
  本地 `.strmgen-*.tmp` 与 `.strmgen-ro-*` 残留先核实再处理；不要批量删除或修改归属记录。
  临时文件和恢复边界见[架构](architecture.md#文件写入与恢复)。
- **恢复后先预览**：先 `sync --dry-run` 核对操作，确认后再恢复正式同步。升级与回退的数据库兼容性见
  [版本记录](../CHANGELOG.md)。

## 多实例与共享锁

输出由生成器单写，其他消费者只读。不支持在写入期间让其他程序改动输出或状态。
输出范围和 SQLite 文件（含附属文件）均不相交的实例可以并行。共享任一输出、存在父子输出
范围或共用 SQLite 文件时，整轮互斥；拆分配置、更换数据库或调整来源顺序不能绕过输出锁。
`sync`、`sync --dry-run` 和 `serve` 使用相同规则。

锁目录仍固定为 `/tmp/strmgen-locks`。同一主机的本机进程应使用同一账号。若多容器访问
同一输出或状态，必须把**同一宿主锁目录对象**挂到该位置并使用一致 UID／GID；
并应保留同一输出映射和归属库。不要用不同的子树挂载隐藏重叠输出的共同祖先；
不能确保共享锁和一致挂载布局时，不要让多实例写入相同或重叠树。
各容器自己的 `/tmp` 里同名的文件不是同一把锁。完全独立的容器可继续用各自的锁目录。

旧版对 `sync.lock` 持有全局排他锁；新版持共享兼容锁，混跑时仍尊重旧版的全局互斥，
只有新版之间能按范围并行。不要手工删除锁文件或在运行时换锁目录；文件存在不代表仍持锁。

活跃租约无法读取或识别时，因无法确认覆盖范围，同一锁目录内的实例会保守地拒绝本轮，
即使各自的输出与数据库不同。单次同步退出 `1`，`serve` 保持运行并按原间隔重试；
持有者释放后，下次准入会回收该租约并重新判断能否运行。
