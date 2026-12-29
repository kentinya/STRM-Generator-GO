# STRM Generator Go

把 OpenList 的媒体目录镜像为本地 `.strm` 文件，供 Jellyfin 扫描和播放。
支持 Linux amd64／arm64，可运行预编译二进制或使用 Docker Compose；
也可配合 [jellyfin-strm-probe](https://github.com/kentinya/jellyfin-strm-probe) 使用。

```mermaid
flowchart LR
    O[OpenList API] -->|目录与元数据| G[STRM Generator Go]
    G -->|生成与更新| F[本地 STRM]
    G -->|文件归属与轮次| S[(SQLite)]
    F -->|只读扫描| J[Jellyfin]
    J -->|播放| D[OpenList 稳定 /d/ 地址]
```

## 快速开始

先准备 OpenList API token、一个可读的源目录，以及 Jellyfin 能访问的稳定 `/d/` 地址。
要求临时签名的挂载不适用。建议先选一个小目录试跑；清理由 `cleanup.enabled` 控制，默认关闭。
`sync.mirror: false` 只禁止开启[清理](docs/configuration.md#清理)，不改变生成或更新行为。

### 下载二进制

在一个新建的安装目录中执行（需 `curl`、`tar` 和 `sha256sum`，无需 Go）：

```bash
version=v1.3.3
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo '仅提供 Linux amd64 / arm64 安装包'; exit 1 ;;
esac
base="https://github.com/kentinya/STRM-Generator-GO/releases/download/${version}"
archive="strmgen_${version}_linux_${arch}.tar.gz"
curl -fLO "$base/$archive" && curl -fLO "$base/SHA256SUMS.txt" &&
  sha256sum --check --ignore-missing SHA256SUMS.txt && tar -xzf "$archive"
```

支持版本查询的二进制可用 `./strmgen --version` 查看版本，无需配置或 token。
新版发布包显示 Git 发布标签，未注入标签的开发构建显示 `dev`；旧发布包没有此命令。

校验并解压成功后，把下方[最小配置](#最小配置)保存为 `config.yaml`，换成实际地址和源目录。
不要直接使用旧发布包示例里的测试端口或目录。先预览、确认无误后再写入：

```bash
read -rsp 'OpenList API token: ' OPENLIST_TOKEN; printf '\n'
export OPENLIST_TOKEN
./strmgen sync --config config.yaml --dry-run
./strmgen sync --config config.yaml
```

把生成的 `data/output/` 添加到 Jellyfin 媒体库（Jellyfin 若在容器中，将目录只读挂载给它）。
想在退出终端或重启后继续定时同步，参见 [systemd 与 EnvironmentFile](docs/deployment.md#systemd-常驻运行)。

### Docker Compose

以普通用户运行（需 Docker Engine 和 Compose 插件）。镜像使用与 GitHub Release 相同的版本标签。
镜像不可用时见[本地构建](docs/deployment.md#构建)。

```bash
git clone https://github.com/kentinya/STRM-Generator-GO.git
cd STRM-Generator-GO
cp deploy/config.example.yaml deploy/config.yaml
mkdir -p deploy/data/{output,state,locks}
(umask 077; cp deploy/.env.example deploy/.env)
printf 'STRMGEN_UID=%s\nSTRMGEN_GID=%s\n' "$(id -u)" "$(id -g)" >> deploy/.env
version=v1.3.3
printf 'STRMGEN_IMAGE=riververtex/strm-generator-go:%s\n' "$version" >> deploy/.env
docker compose --env-file deploy/.env -f deploy/compose.yaml pull strmgen
```

编辑 `deploy/.env`，填入真实 `OPENLIST_TOKEN`（不要提交该文件；[凭证说明](docs/deployment.md#compose-凭证)）。
编辑 `deploy/config.yaml` 中的 OpenList 地址和源目录，保留 `/output`、`/state` 路径。
OpenList 在宿主机上时可用 `http://host.docker.internal:5244`，但它必须监听容器可达的地址；
OpenList 在其他容器时见[容器网络排障](docs/troubleshooting.md#容器连不上-openlist)。

```bash
docker compose --env-file deploy/.env -f deploy/compose.yaml run --rm strmgen \
  sync --config /etc/strmgen/config.yaml --dry-run
# 预览无误后启动；serve 启动即同步，之后默认每轮结束后等 60 分钟。
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d
docker compose --env-file deploy/.env -f deploy/compose.yaml logs -f
```

输出在 `deploy/data/output/`，只读提供给 Jellyfin。保留 `deploy/data/state/` 和锁目录。

### 最小配置

下面是本机二进制示例；容器用 [Compose 示例配置](deploy/config.example.yaml)。

```yaml
openlist:
  api_url: "http://127.0.0.1:5244"
  public_url: "https://openlist.example.com"
  token_env: "OPENLIST_TOKEN"
sources:
  - remote: "/Movies"
    output: "./data/output/Movies"
database:
  path: "./data/state/strmgen.db"
```

`api_url` 给生成器使用；`public_url` 换成 Jellyfin 可访问的 OpenList 前缀，不含 `/d/`。
相对路径从启动目录计算。其余字段见[配置参考](docs/configuration.md)。

## 常用命令

- 帮助：`./strmgen help`；预览或单次同步：`./strmgen sync --config config.yaml [--dry-run]`。
- 前台定时同步：`./strmgen serve --config config.yaml`；按 Ctrl+C 停止。
- 停止容器：`docker compose --env-file deploy/.env -f deploy/compose.yaml stop`。

退出码：`0` 成功，`1` 运行失败、锁忙或取消，`2` 参数或配置错误。

## 文档

- [配置参考](docs/configuration.md)：完整字段、扩展名、外挂字幕、安全清理、Telegram。
- [部署与恢复](docs/deployment.md)：容器挂载、长期运行、凭证、共享锁和备份。
- [常见问题](docs/troubleshooting.md) · [版本与升级](CHANGELOG.md#升级前必读) · [发布包](https://github.com/kentinya/STRM-Generator-GO/releases)
- [架构](docs/architecture.md) · [需求](docs/requirements.md) · [开发流程](docs/development-workflow.md)
