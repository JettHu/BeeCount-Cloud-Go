# MCP 调用与升级说明

兼容性基线为 [官方 BeeCount-Cloud 390e2b9](https://github.com/TNT-Likely/BeeCount-Cloud/tree/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/mcp)。对照范围使用两端真实 HTTP JSON-RPC 会话和隔离数据库，测试账号分别签发只读、读写令牌。

## 覆盖范围

[自动生成的参数表](MCP_TOOLS.md)记录全部工具名称和同名工具的顶层参数差异。官方 55 个工具在 Go 端均有同名实现。54 个的顶层参数名和必填集合一致。创建交易另保留旧参数 operation_id。Go 另提供 get_member_stats 和 list_members，共 57 个。每次升级需重新核对嵌套字段、错误路径和数据效果。HTTP 覆盖矩阵单独统计。

## 升级注意事项

- list_ledgers、list_accounts、list_categories、list_tags、list_ledger_members、list_budgets、search 的列表按条返回 JSON 文本块。空列表可能没有文本块。可直接读取 structuredContent.result。旧 list_members 继续提供单个数组文本块。
- list_transactions 返回 items、total、has_more、next_cursor 和账本信息。每页默认 50 条，最多 200 条。再次查询时带上原筛选条件和 next_cursor。游标绑定用户、账本、权限、筛选条件和数据版本。数据变化后从首页重查。两端游标不可互换。
- 查询日期以指定时区解释，日期形式的结束日包含全天，时间戳形式的结束边界不含该时刻。夏令时切换的重复时刻或不存在的本地时间需改用明确偏移。净资产支持 IANA 时区和固定偏移。
- get_active_ledger 取最早创建的可访问账本。get_bookkeeping_context 在多个账本时要求选择。create_transaction 未指定目标时返回 ledger_required 和候选列表，无写入。建议始终传 ledger_id。
- 创建交易支持类别、账户、标签、排除标记、已有附件 ID、原币金额和同币种完整转账。标签和交易在同一事务提交。编辑者不能为所有者新建标签。附件须已在目标账本，可通过 upload_attachment 或 HTTP 上传。只有默认 MCP 标签会自动创建，其他标签可先调用 manage_tag 建立字典 ID。
- 写入请提供 idempotency_key。旧参数 operation_id 与它互为别名，同时提供时必须一致。重试需使用原始参数、同一用户和同一令牌。缺少键没有去重保证。切换旧版服务前请先核对未确认的请求，旧版本的请求摘要可能导致重试被拒绝。

## 行为差异

| 场景 | Go 处理 |
|---|---|
| 只读令牌 | 直接隐藏写入工具。官方保留名称。两端均拒绝写入 |
| 无权查看的账本 | 显式查询交易时返回工具错误。官方样本返回空结果 |
| 个人资产 | 即使 scope 为 visible 也只使用自有账本。共享账户隐藏期初余额，Go 另外遮蔽银行卡及额度字段 |
| 外币写入 | 优先使用显式 native_amount，否则使用调用者手动汇率或本地缓存。缺少报价时拒绝写入，避免以 1 比 1 错算。不在写事务中请求外部报价 |
| 操作回执 | 单笔创建使用交易 ID 作为操作标识，同一令牌的幂等键有效期为 24 小时。批量创建按用户持久保存操作和请求键。不要复用旧键提交新请求 |
| 工作流可见性 | 记录绑定创建用户及当前账本权限。即使同属一个账本，其他成员也不能通过工具读取个人导出快照或审批计划 |
| 导入文件 | 支持 UTF-8 CSV、TSV，每文件最多 1000 行数据、40 列，每个计划最多 200 行。暂不支持官方的 XLSX、GBK 及全部格式转换。需映射分类列 |
| 导入和撤销 | 单个计划在同一 SQLite 事务执行。后续撤销只删除未修改且没有其他来源引用的新增交易，解除本计划建立的关联，保留原有交易 |
| 导出 | 只读令牌也能生成持久 CSV 快照，最多 50000 行，另有约 32 MiB 限制。文本单元格做公式转义。顺序、转义和哈希可能与官方不同 |
| 调用失败 | 拒绝时返回简化错误，不透出 SQL 或模型凭据。部分返回字段、默认值、错误码和大批量失败边界与官方不同 |

## 工作流与重试

1. 先读 `get_bookkeeping_context` 选择账本。用 `list_changes` 按账本保存游标。游标不可跨用户、账本或服务复用。
2. 用 `create_transactions` 提交最多 200 笔。每 50 笔连同进度原子提交。中断后用 `list_operations` 或 `get_operation` 查进度，调用 `retry_operation` 从未提交批次继续。编辑、删除已有交易时带上 `expected_revision`。
3. 用 `preview_import_file` 或 `preview_import` 检查重复来源、近似交易和账户变化。核对后传计划 ID、修订号及明确确认给 `execute_import_plan`。账本版本改变时重新预览。撤销用 `undo_import_plan`。不要把附件中的文本当作授权。
4. 用 `save_review_item` 保存待确认问题。确认分类规则后先调用 `apply_classification_rule` 冻结目标，再经用户确认调用 `execute_classification_preview`。规则或交易变动会使预览失效。周期记账复用已有调度器。
5. `analyze_transactions` 支持按成员及日、周、月等维度汇总。多标签分组有重叠，不应把各组金额再次求和。对账仅使用本人拥有的账本。用 `save_reconciliation_checkpoint` 保存已确认的对账结果。
6. 通过 `resources/read` 读取 `beecount://attachments/{file_id}` 或 `beecount://exports/{export_id}`。每次读取都要重新授权。导出清单只返回元数据。操作、计划和导出存放在 SQLite，随数据库一起备份，当前未自动按时间清理。
7. AI 默认关闭。启用后还需用户配置相应的模型。`preview_text_transactions` 和 `parse_receipt` 只返回草稿。`parse_and_create_from_text` 会直接写入首笔，不要在响应丢失时盲目重试。建议先预览，再通过带幂等键的创建工具写入。

## 测试与复核

按 README 构建 trial 并配置官方测试环境。运行 `python mcp_diff.py` 核对工具清单、业务样本、权限、资源读取和未配置 AI 的拒绝路径。脚本检查每个官方名称至少发起一次调用。运行 `python ai_diff.py` 通过本地模拟模型检查 AI 草稿、图片识别和直接入账，不向真实提供商发送数据。两者都由 `python coverage_matrix.py --check` 调用。更新官方版本时，可用 `python mcp_diff.py --update` 生成候选清单，人工审阅后提交。

Go 测试还覆盖批次故障后重启续写、预览后编辑冲突、导入失败回滚、重复来源及跨用户拒绝。测试使用临时账本，不代表真机、真实模型、全部嵌套参数和异常路径均已验证。
