# 开发与接口参考

[中文首页](README.md) · [English](README.en.md) · [贡献指南](CONTRIBUTING.md)

## 构建与验证

需要 Go 1.27.5、CGO 和 C 编译器。部署说明见 [安装、升级与回滚](deploy/README.md)。生产环境无需 Python、Bun 或 Docker。可选远端复制需要 rclone。

```sh
go build -o trial .
./trial version
./trial --help
go vet ./...
go test -race ./...
BC_TEST_BINARY="$PWD/trial" go test -count=1 ./deploy
```

## 官方协议差分

使用 [BeeCount-Cloud](https://github.com/TNT-Likely/BeeCount-Cloud) 的 Python 服务。建议独立使用 Python 3.12 虚拟环境，BC_OFFICIAL_ROOT 指向可信的官方源码目录。测试会执行该目录的代码。复现本轮请使用提交 390e2b91786e14d6624f938cce2bb98b41bbcab7，检查新版本时换为对应提交。

```sh
export BC_OFFICIAL_ROOT="$PWD/../BeeCount-Cloud"
python3 -m pip install -c parity-constraints.txt -r "$BC_OFFICIAL_ROOT/requirements.txt"
python3 official_contract.py
python3 coverage_matrix.py --check
```

完整差分测试还需在 PATH 中安装 rclone，测试只使用临时目录。测试入口直接启动两端，在独立临时库使用合成账号回放，要求已生成 trial。对照范围、归一化和已知差异见 [移动端报告](IOS.md)。

[HTTP 覆盖矩阵](COVERAGE.md) 来自人工路由清单与真实双端测试。增加接口时同步维护 go_routes.txt，运行 python3 coverage_matrix.py 并审阅变化。[发布前检查](RELEASE_REVIEW.md) 记录第三方来源和授权待办。

## 可选 AI 记账与文档问答

默认关闭。连接测试、模型发现、文本及图片草稿需要显式开启并配置可信的模型 API 地址。示例、数据发送范围及限制见 [AI 配置与协议差异](AI_PARITY.md)。识别结果需由用户确认，解析接口不会创建交易。运行 `python3 ai_diff.py` 比较官方服务与本地 Go 服务，无需真实模型或密钥。

文档问答独立默认关闭。启用 AI 记账后，仍须配置 BC_RAG_ENABLED、索引来源和嵌入服务，在管理端首次刷新。问答只检索使用文档。问题会发给嵌入服务和聊天服务。运行 `python3 docs_diff.py` 检查索引更新、权限与流式问答。

## 本地管理员与 Web 验证

使用运行服务的系统用户和同一数据目录，首次启动前可创建一个独立管理员。密码通过标准输入传入，示例中的文件仅限该用户读取，勿将凭证放入仓库。

```sh
./trial init-admin "$DATA_DIR" admin@example.org < "$PASSWORD_FILE"
```

已有管理员或同名用户时拒绝执行。不会自动提升首位注册用户。管理员在 Web 登录后可以管理普通账户。删除操作停用用户并撤销访问，保留账本。设备登录 IP 仅记录直连对端，经过反向代理时显示代理地址。诊断日志仅保留有限的请求摘要，快照不返回原文。数据清理只自动解除交易失效的分类、账户、转入及转出账户引用，保留历史名称。其他异常只报告。备份管理的配置、密钥边界和离线恢复流程见 [备份说明](BACKUP.md)。

可选 Web 回归使用和差分测试相同提交的官方前端构建目录，外部 Node 项目安装 playwright-core（验证版本 1.66.1）。三个路径使用绝对路径。脚本会执行所选构建产物，仅使用可信来源。

```sh
export BC_WEB_DIST="$BC_OFFICIAL_ROOT/frontend/apps/web/dist"
export BC_PLAYWRIGHT_ROOT="/path/to/node-project"
export CHROME_BIN="/path/to/chrome"
python3 web_smoke.py
```

脚本启动隔离的临时 Go 实例，登录后检查概览、用户、设备、健康、交易、清理和备份页面的地址和关键文本。健康页的知识库状态请求也必须成功。未覆盖各页的全部交互。

## HTTP 层

服务使用标准库 net/http 管理生命周期、请求上下文、TLS 和优雅停机。WebSocket 使用 gorilla/websocket。在 [routes.go](internal/server/routes.go) 按业务模块注册 ServeMux 路由。新增接口同时维护 go_routes.txt 和双端测试。若嵌套路由与分组中间件的需求增多，再评估 Chi。

## 跟踪官方升级

- `python3 golden.py --offline` 只运行 Go 服务，用已审阅的合成数据检查 REST、快照和家庭权限。完整 parity.py 会再次启动官方服务，核对相同行为并执行其余双端用例。
- `python3 official_contract.py` 检查官方 OpenAPI 操作和组件、SQLite 模型 DDL 与索引、Alembic 文件。报告变化的名称，差异退出码为非零。它比较两个官方版本，无法证明 Go 已支持所有接口，也不要求 Go 数据表与官方同构。文档描述、依赖版本和迁移注释也可能触发提示。
- [CI 配置](.github/workflows/compat.yml) 在推送、PR 或手动触发时测试固定提交。每周一 UTC 04:31 及手动触发时只查询官方 main 的提交号，变化会使监测任务失败。不会执行未审阅的新提交、替换基准或部署。需要工作流进入远端默认分支并启用 Actions 后定时任务才会运行。
- 升级时先审阅上游代码和依赖，在无真实凭证的临时环境将 BC_OFFICIAL_ROOT 指向候选提交，执行上述检查。需要新候选文件时使用下列命令。每个目标文件必须尚不存在。核对差异、补测试并验证后，手动更新两个基准及工作流的 OFFICIAL_REV。不要把实际账本、请求日志或认证响应作为样本。

```sh
scratch=$(mktemp -d)
python3 official_contract.py --export "$scratch/contract.json"
python3 golden.py --export "$scratch/golden.json"
diff -u official_contract.json "$scratch/contract.json"
diff -u official_golden.json "$scratch/golden.json"
```

## 代码结构与数据

- main.go 分派命令。internal/server 处理 HTTP、认证、WebSocket 和后台任务。部分同步推送与资源更新逻辑仍与 SQL 同处此包。
- internal/push 管理冲突裁决、重试判断、批量回执与冲突采样。
- internal/feed 管理增量分页、游标和共享余额脱敏。internal/transaction 处理交易补丁与字段校验。数据库查询、快照扫描和游标写入位于 internal/store。
- internal/ledger 定义成员与所有权规则。internal/schedule 计算周期日期。internal/store 管理 SQLite、事务与成员查询。
- internal/ops 处理备份、校验和恢复。deploy 内嵌 systemd 模板。配置、密钥、用户数据均应放在仓库之外。
- 数据库按 [业务模块](internal/store/schema) 建表。新库使用 SQLite user_version=2，打开 BCGO 格式 1 时在事务内升级，使用独立的 BCGO 应用标识和 beecount.sqlite 文件。新部署使用空目录。原型库请保留原件并使用单独目录。

## 移动端功能

支持交易新增、部分修改、删除、显式恢复、简单转账、分页、设备恢复、邀请和按记账人统计。支持账本设置、账户、分类、标签、交易读写及计数，支持同币种私人账本间移动交易，支持个人资料、头像、分类图标和手动汇率。整本上传仅适用于初始化和没有逐笔交易或预算修改的账本。

周期规则保存在 SQLite，进程启动时及每分钟扫描到期规则，每条规则每次最多处理 32 笔。入账和推进规则进度在同一个事务完成。预算用量按请求时区和账本起始日计算，可附带本期周期支出预留。仅适用于新建规则，暂不接管手机上已有的周期任务。详情见 [兼容性报告](IOS.md)。

SQLite 使用 WAL 和 FULL 同步，默认单写连接、最多两个只读连接。提供加密恢复演练和 HTTPS/WSS 测试。复现方法与限制见 [并发及恢复验证](OPERATIONS.md)。

[每日加密备份](BACKUP.md) 可独立部署，支持在线快照、定时调度、rclone 复制和恢复校验。

已实现部分管理接口，未接入生产库，未内置 Web 前端。REST base_change_id 仍只回显。请勿对公网开放。

### 工作区报表

`GET /api/v1/read/workspace/analytics` 按成员可见账本统计收支、分类、周期和年度异常。按账本设置的月初日切分，支持 natural_month、tz_offset_minutes 与 ledger_id。交易按行聚合，排除不计入统计项。用户范围由登录身份决定，未开放管理员跨用户查询。

`GET /api/v1/read/workspace/net-worth-history` 按月回放账户、转账和负债。未指定账本时仅计算本人拥有的账本。多币种需要在个人资料设置本位币。手动汇率优先，缺少报价时按需请求自动汇率。历史月份统一使用当前可用报价折算，未能折算的账户不纳入合计。跨币种比较前请检查汇率覆盖范围。

支持 `read/summary`、工作区交易查询和 CSV 导出、账户余额、分类和标签统计、记账天数以及单账本附件画廊。工作区按当前成员关系限定账本。未指定账本时，个人账户余额不计入加入他人的共享账本。交易列表同时返回创建者和最后编辑者。CSV 对可能被表格软件执行的文本单元格添加单引号前缀。

年度回顾使用 `GET /api/v1/read/ledgers/{ledger_external_id}/annual-story?year=2024&zone=Asia%2FShanghai`，需要系统时区数据。预览仅报告完整年度的活跃天数和笔数。回顾不返回明细和备注。缺少本币折算值时隐藏金额总计和分类金额。

Web 通知支持设备连续同步失败和缺失父分类，按事件记录已读状态。暂未接入官方备份调度告警。删除账本仅允许所有者操作，将清除该账本的交易、预算、周期规则、交易附件、邀请和成员关系，保留删除事件供原成员补拉。该操作无法通过撤销恢复，账户和分类等个人资源仍保留。当前删除后不能用原账本 ID 重建。

### 自动汇率

登录后调用 `GET /api/v1/read/exchange-rates?base=CNY` 获取公共报价。返回的 rates 使用 1 单位本位币可兑换的外币数量，净资产计算使用其倒数。手动汇率按 1 单位外币可兑换的本位币数量存储，用户之间互不覆盖。原始报价接口不合并个人覆盖值。

使用 `PUT /api/v1/write/exchange-rate-overrides` 提交 `{"base_currency":"CNY","quote_currency":"USD","rate":"7.20"}`。rate 是字符串，数值须大于 0.000001 且小于 10 亿。用 `DELETE /api/v1/write/exchange-rate-overrides?base_currency=CNY&quote_currency=USD` 撤销。变更只同步给当前用户的设备。

默认先访问 Fawaz 的三个 jsDelivr 节点，再尝试 Frankfurter v1。只发送币种查询，不转发客户端令牌或账本内容。可信自定义源需支持 `/v1/latest?base=CNY`，返回 date、rates。配置自定义源后不再回退到外部公共服务。详见[运维说明](OPERATIONS.md)。


### 批量写入和二次认证

批量新增每次 1 至 50 笔，失败整批回滚。批量删除每次 1 至 200 个 ID，去重并返回逐项失败。支持 Idempotency-Key。启用 AI 后，attach_image_id 可将确认过的截图转成共享附件。编辑者可以使用已有共享标签，无权通过批量交易为所有者创建新标签。

二次认证默认关闭，支持 TOTP 和十个一次性恢复码。启用前先完成[密钥备份](BACKUP.md)。登录挑战和待确认的设置均有效 5 分钟。同一用户只保留最新挑战，每次挑战最多尝试五次。成功使用的 TOTP 时间步不能重用，连续操作时等待验证器显示新码。启用时撤销其他会话。启用状态和恢复码不能从其他实现的数据库直接迁移，双方的密钥封装及数据格式不同。

### MCP 与个人访问令牌

[与官方 MCP 的调用差异](MCP_REVIEW.md)和[工具清单](MCP_TOOLS.md)独立于 HTTP 接口统计。

以普通登录会话调用 `POST /api/v1/profile/pats`，请求体为 `{"name":"desktop"}`。省略有效期时默认 90 天，默认只有 `mcp:read`。创建时仅返回一次完整 token，服务端保存摘要和显示前缀。请用客户端的密钥存储，避免写入仓库、命令历史或代理日志。

将支持 Streamable HTTP 的客户端指向服务的 `/api/v1/mcp`，使用 Bearer 令牌。仅在可信本机或 HTTPS 下使用。服务无状态，拒绝带 Origin 的浏览器请求。令牌继承用户可访问的账本范围，无法限制到某一本。可用工具如下。

- `mcp:read` 支持 28 个读取工具，包括按家庭成员分析、对账、附件读取和 CSV 导出。用 `get_bookkeeping_context` 查看可选账本、当前角色、可用工具能力和字典 ID。余额和净资产只查询本人拥有的账本。
- 增加 `mcp:write` 后共可用 57 个工具，涵盖官方 55 个名称。支持批量记账、来源关联、导入撤销、分类预览、周期规则及字典管理。可通过 `create_transaction` 创建收入、支出或同币种转账。多个账本时必须明确指定 ledger_id。建议传入带时区的 happened_at 和唯一 idempotency_key。相同令牌下重试同一笔时沿用原键，保留期为 24 小时。旧参数 operation_id 仍可使用。
- 通过 `GET /api/v1/profile/pats` 列出令牌，`DELETE /api/v1/profile/pats/{pat_id}` 撤销。调用记录位于 `GET /api/v1/profile/mcp-calls`，每人最多保留 1000 条，不记录工具参数和结果。恢复旧数据库后需重新检查令牌是否应撤销。

批量创建最多 200 笔，每 50 笔提交一次。中断后通过 `get_operation` 核对进度并用 `retry_operation` 续传。导入先预览，再确认执行。AI 工具仍须显式启用并配置模型，`parse_and_create_from_text` 会直接写入第一笔草稿。

升级前请检查自定义客户端。list_transactions 现在返回带 items 的分页对象。账本、标签、账户和分类列表按条返回文本块，同时提供 structuredContent.result。旧版 list_members 仍使用单个数组文本块。详情见 [MCP 迁移说明](MCP_REVIEW.md)。

### 附件与导入

`GET /api/v1/attachments/{file_id}/thumbnail` 复用原文件权限。按需从 JPEG、PNG、GIF 首帧生成最长边 640 像素的 JPEG。最多 1600 万像素，单边不超过 16384，同时仅解码一张，忙时返回 503。原件不变，缩略图不落盘。

账本所有者可用 `POST /api/v1/import/upload` 提交 multipart 表单 file、target_ledger_id、tz_offset_minutes。UTF-8 CSV 最多 1 MiB、1000 行数据、40 列。可用表头为日期、类型、金额、分类、账户、转出账户、转入账户、备注、标签、币种。请核对映射，未映射列不参与导入。时间不含时区时使用表单中的分钟偏移，默认 UTC。仅支持账本币种，最多两位小数。暂不支持 XLSX、平台专用账单和子分类。

上传后使用 `POST /api/v1/import/{token}/preview` 调整 mapping 和 dedup_strategy。先检查样本、错误、将新建的分类、账户和标签。默认 skip_duplicates 按类型、金额和时间去重，不检查备注，可能跳过同一时刻的相同金额。库内时间需与导入后的 UTC 字符串一致。insert_all 保留重复项。执行 `POST /api/v1/import/{token}/execute` 后读取 SSE 终态 complete 或 error，不能仅凭 HTTP 200 判断成功。任一行无效则整批不记账。支持 `DELETE /api/v1/import/{token}` 取消。预览在内存保留 30 分钟，每人最多两份，进程最多八份，重启后需重新上传。

本地协议测试见 `python3 access_diff.py`、`python3 files_diff.py` 和 `python3 workspace_diff.py`，使用上述官方对照环境和新构建的 trial。
