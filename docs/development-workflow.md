# 开发与维护

长期约束见 [AGENTS](../AGENTS.md)，业务规则见[需求](requirements.md)，
包职责见[架构](architecture.md)，交付与验收见[路线图](roadmap.md)。

## 环境安装

需要 Linux amd64／arm64、Python 3.11+、Git 和 HTTPS；Docker／Compose／Buildx 仅在
容器测试时需要。工具版本、源码 SHA、归档摘要和必需文件由[环境规范](../dev/environment-spec.json)
固定；Go 版本与 `.go-version`／`go.mod` 一致，不自动追随 latest。

```bash
python3 scripts/development_environment.py install
python3 scripts/development_environment.py install-cc
python3 scripts/development_environment.py doctor
bash scripts/go-local version
python3 scripts/development_environment.py smoke
python3 scripts/quality.py
```

安装器校验 SHA-256 后写入 `artifacts/dev-env/`；wrapper 隔离 Go 缓存，默认 CGO=0，
禁止自动切换工具链。固定 Zig C 工具链仅用于 race／CGO，不是产品运行依赖。
离线安装可传 `install --sdk-archive <固定ZIP>` 和 `install-cc --cc-archive <固定归档>`。
`smoke` 检查 SDK、标准库和双架构交叉编译，不生成产品二进制或代替 ARM64 原生运行。

[Dependabot](../.github/dependabot.yml) 每周检查 Go 模块、Docker 基础镜像和 GitHub Actions，提出
更新 PR。更新 Go 工具链时，须同步核对 `.go-version`、`go.mod`、`dev/environment-spec.json`
中两架构的归档及校验值，以及 `Dockerfile` 中官方构建镜像的多架构摘要；基础镜像版本变更时
同步核对准备阶段、运行阶段与镜像标签。合并前重跑相应构建和回归，不能只更新单处版本。

```bash
CC="$PWD/artifacts/dev-env/cc/bin/cc" CGO_ENABLED=1 bash scripts/go-local test -race -count=1 ./...
```

## 测试入口

| 检查 | 命令或驱动 |
|---|---|
| 必需文件、Go 版本与本地文档链接 | `python3 scripts/check_repository.py` |
| Python 工具回归 | `python3 -m unittest discover -s tests -v` |
| 常规质量 | `python3 scripts/quality.py`：仓库基础检查、Python、语法／空白、gofmt、vet、Go test／build |
| Go 产品回归 | `bash scripts/go-local test ./...`；覆盖配置、API、协议、路径、SQLite、同步／清理、恢复、锁和调度 |
| CLI／Mirror／故障恢复 | `scripts/run_isolated_sync_integration.py` |
| 真实 OpenList Get／缓存／权限边界 | `scripts/run_openlist_absence_integration.py` |
| 定时、多进程和取消 | `scripts/run_serve_integration.py` |
| 容器、挂载、重启和共享锁 | `scripts/run_container_integration.py`，镜像构建见[部署](deployment.md#构建) |

构建发布与故障注入二进制；后者只供隔离测试，不用于生产：

```bash
mkdir -p artifacts/bin artifacts/validation-evidence
bash scripts/go-local build -trimpath -o artifacts/bin/strmgen ./cmd/strmgen
bash scripts/go-local build -tags strmgen_testhooks -trimpath \
  -o artifacts/bin/strmgen-testhooks ./cmd/strmgen
RUN_DIR="$(mktemp -d artifacts/validation-evidence/sync-local-XXXXXX)"
python3 scripts/run_isolated_sync_integration.py --binary artifacts/bin/strmgen \
  --fault-binary artifacts/bin/strmgen-testhooks --scenario all --output-dir "$RUN_DIR"
SERVE_RUN_DIR="$(mktemp -d artifacts/validation-evidence/serve-local-XXXXXX)"
python3 scripts/run_serve_integration.py --binary artifacts/bin/strmgen \
  --fault-binary artifacts/bin/strmgen-testhooks --output-dir "$SERVE_RUN_DIR"
```

四个集成驱动的 `--output-dir` 必须位于 `artifacts/validation-evidence/` 且为新空目录。
真实 OpenList 驱动只创建自有专用容器；先检查其 `--help` 和固定镜像身份，再运行：

```bash
mkdir -p artifacts/task-2.1/bin artifacts/validation-evidence
bash scripts/go-local test -c -tags openlist_integration \
  -o artifacts/task-2.1/bin/openlist-integration.test ./internal/openlist
OPENLIST_RUN_DIR="$(mktemp -d artifacts/validation-evidence/openlist-local-XXXXXX)"
python3 scripts/run_openlist_absence_integration.py \
  --test-binary artifacts/task-2.1/bin/openlist-integration.test \
  --output-dir "$OPENLIST_RUN_DIR/real-openlist"
```

真实服务未配置时的 SKIP 不算真实兼容 PASS；Python 测试不启动真实外部服务。
固定万文件和 Jellyfin／插件八行实际决定属于独立验收，不能用预测模型或合成夹具替代，
预期矩阵见[需求](requirements.md#插件决策验收矩阵)。

验证用于确认功能、相关回归与失败恢复，优先复用现有测试和驱动，只补必要用例；
不以工具代码量或报告数量代替产品结果，不另建无关测试平台。
探测须从现有 CLI、测试或集成驱动入口进入，并对应实际使用中的触发路径；
不得猜造不存在的入口，或脱离用户操作构造无法触发的问题。

## 合成夹具

```bash
python3 scripts/mock_openlist.py
```

默认只监听 `127.0.0.1:15244`，公开假 token 为 `strmgen-fixture-only`，Ctrl-C 停止。
数据见 [openlist.json](../dev/fixtures/openlist.json)，包含分页、中文特殊名、可选哈希／Size
和合成错误。夹具无真实媒体、稳定播放端点或对外请求；`raw_url` 中的假签名用于防止误复制。

```bash
curl --fail http://127.0.0.1:15244/api/fs/list \
  -H 'Authorization: strmgen-fixture-only' -H 'Content-Type: application/json' \
  -d '{"path":"/Movies","page":1,"per_page":2,"refresh":false}'
```

可选 [dev/compose.yaml](../dev/compose.yaml) 使用同一端口，运行前停止原生夹具。
不要停止占用端口的其他服务；另一工作副本使用独立 project／端口。该夹具不挂生产路径。

## 开发与验证

在用户授权范围内修改。先检查工作区和相关实现；影响业务规则时明确边界，并更新需求与
相关文档。按风险选择验证，报告实际结果及未验证项。
需要记录任务时，使用 [TASK](../TASK.md) 的三段模板：要做什么、怎么做、目标是什么。

| 等级 | 适用变更 | 检查 |
|---|---|---|
| T0 | 事实文档 | 相关链接、仓库基础检查、补丁空白 |
| T1 | 增加已有行为测试 | 新增与受影响测试 |
| T2 | 单一低风险模块 | 聚焦测试与静态检查 |
| T3 | API／CLI／配置等跨模块接入 | 聚焦、相关集成与受影响回归 |
| T4 | 持久化、原子写入、删除、并发、迁移和真实兼容 | 全部已有回归及适用真实运行／故障恢复／打包验证 |

先运行新增、已知失败及直接影响检查；最终候选执行对应等级门槛。
完整套件覆盖聚焦检查时不机械重复；真实服务、重启或删除恢复的独立要求仍执行。
证据复用须匹配准确输入和原始产物，不只看报告标签。不能删测试、弱化断言或隐藏首次失败换取通过；
验证范围有调整时说明原因。

## 证据与 Git

记录源码 SHA、未提交输入摘要、命令／cwd、工具与依赖、配置／夹具身份、退出码、计数、耗时、
原始日志、产物摘要、首次失败／重跑、验收映射、复用和未运行项。证据放
`artifacts/validation-evidence/<run-id>/` 或 CI artifact，保留至最终决定；本机证据不等于远端可读。
正常恢复应独立枚举目录并传播 sync 失败；出现观察清除待提交缺失；样本恢复必须使用原始前值，
不能拿已修改配置冒充。外部决定须关联原始字节、正常基准、单变量和当次日志，预测、启动、成功分别报告。

提交前检查 status、完整 diff、未跟踪文件、秘密与空白；显式暂存，不自动 push 或改写历史。
没有真实 Git 身份时保留未提交状态。

## 文档维护

仓库文档以 [README](../README.md#文档) 为入口。需求维护业务规则，架构维护实现职责，
路线图汇总已交付能力，历史记录通过固定 Git 提交追溯。
文档整理不改变历史结论。纯文档维护核对路径／锚点、历史提交可达性、内容来源和补丁空白，
无需重跑产品、真实服务或规模测试。

## 历史记录

已完成任务的原合同、计划、报告与审查从以下固定祖先提交查看：

浅克隆（如 `git clone --depth 50`）可能不包含这些提交，本地 `git show` 会失败。
请使用包含对应提交的完整克隆，或在浅克隆中运行 `git fetch --unshallow` 补齐历史；
只阅读文档时，也可直接打开[路线图](roadmap.md)中的 GitHub 固定提交链接。

| 内容 | 检查点 | 文件／目录 |
|---|---|---|
| Slice 1–4 旧计划、角色经验、Slice 4 A 审查与资产清单 | `4d16846722f31aa9615494b90df715cf4b5bb6df` | `docs/`、`Task/` |
| Task 4.4–4.6 验收脚本及夹具的最后维护版本 | `656bfe7a66c32eb47e69ebc92b51d709ba85f0a1` | `docs/task-4.4-artifacts/`、`docs/task-4.5-artifacts/`、`docs/task-4.6-artifacts/` |
| Task 5.1 正式计划、完成报告、首次失败／修复及独立 B 审查 | `85a31337bb1a36bba9198fd8ff77959fc8d151cd` | `TASK.md` |
| Slice 5 完整原合同与 A 最终审查 | `4ee49b872dba0964de1c62ec11d63b1717221b7a` | `SLICE.md` |
| Task 6.1 完整计划、完成报告、B 审查、P2 自复核、真实送达记录与 A 首次退回补证 | `89bf67b7868561ab27f307ea88604a65136f4f7f` | `TASK.md`、`SLICE.md` |
| Slice 6 A 最终验收与原 Task 6.1 本地证据索引 | `03e9e94f431bcf1367e6c65bec13829db43a09ee` | `SLICE.md`、`artifacts/task-6.1/EVIDENCE.md` |
| FIX-TG-01 原计划、实施报告、B 首次退回及完整真实预览发送记录 | `1afb5aa36fc541cd04e1c31451979253a49767b6` | `TASK.md` |
| FIX-TG-01 用户最终确认与独立 B 关闭 | `1f193b798744ef96083a788a7deeb37d4e6c5b0c` | `TASK.md` |
| Slice 7 完整合同、Task 7.1 计划／修正／独立 B 最终审查 | `08c22cb5cd743db71182f523185043c038e05590` | `SLICE.md`、`TASK.md` |
| FIX-SUB-01 完整计划、实施、B 首次审查与修正交接 | `571ebd8486f8e2806d931466e3e338067a52bb03` | `TASK.md` |
| Slice 7 最终验收、FIX-SUB-01 最终复评及 FIX-CLEANUP-DIR 交付 | `f32c0b099b65897c1a6fd032d546569556e342a7` | `SLICE.md`、`TASK.md` |

```bash
git ls-tree -r --name-only 4d16846722f31aa9615494b90df715cf4b5bb6df -- docs Task
git show 4d16846722f31aa9615494b90df715cf4b5bb6df:docs/slice-4-a-final-review.md
git show 85a31337bb1a36bba9198fd8ff77959fc8d151cd:TASK.md
git show 4ee49b872dba0964de1c62ec11d63b1717221b7a:SLICE.md
git show 89bf67b7868561ab27f307ea88604a65136f4f7f:TASK.md
git show 03e9e94f431bcf1367e6c65bec13829db43a09ee:artifacts/task-6.1/EVIDENCE.md
```

历史“当前”、授权与 UNKNOWN 仅属原时点，不转成新权限或无泄露证明；Slice 4 临时认证已撤销。
`artifacts/` 中的媒体、隔离服务数据、原始日志与专用工具不随克隆提供。
原开发机的固定数据集和三个脚本继续保留，文档维护不删除或重建这些资产。
