# 移动端协议验证

[官方 Python 对照提交](https://github.com/TNT-Likely/BeeCount-Cloud/commit/390e2b91786e14d6624f938cce2bb98b41bbcab7)。本轮使用官方 FastAPI 应用和独立 SQLite 测试库，按模型建表，关闭 lifespan 后台任务。覆盖 HTTP 行为，不覆盖官方安装迁移、定时任务或整个 iOS 应用。运行方法见 [README](README.md)。

| 脚本 | 范围 | 本轮 |
|---|---|---|
| compare.py | REST 写入、交易归属、全量快照内容 | 一致 |
| sync_diff.py | 上传、增量拉取、游标、操作回执、冲突及全量恢复 | 49 个一致，3 个编辑人差异和 1 个移除成员后的写入差异 |
| mobile_diff.py | 账户、分类、标签、交易、周期规则 | 14/14 |
| family_diff.py | 成员权限、设备、转让和转回 | 22 个检查点通过 |
| extended_diff.py | 预算增删改查、周期预留、排除项、附件隔离与移动、回滚和重试 | 28 个检查点通过，含下述授权差异 |
| supplement_diff.py | 头像、图标、成员、邀请、设备、账本元信息、移动预检等 | 补齐 16 个 HTTP 操作的成功样本 |
| ios_flow.py | 双账号邀请、逐笔记账、月统计、移除成员、重建 | 金额一致，保留下列两项差异 |

随机 ID、生成时间按场景替换或忽略。REST 快照内容按备注整理后比较。同步差分保留游标和冲突内容，接受等价 UTC 时间格式，仅在相邻交易的 happenedAt 和 txIndex 相同时按 syncId 排序。检查点数量不代表接口覆盖率。旧版依赖 Workers 的测试与本轮不同，不能合计。

## 移除成员后的离线写入

成员重新加入后可以读取共享账本，重复提交同一笔交易没有重复记账。再次移除成员后，使用该成员设备向原外部账本 ID 补传新交易，锁定版本的 Python 接受请求，并向该成员返回仅含新交易的独立快照。Go 返回 403，不自动建立同名账本。两端原所有者的账本中都没有这笔新交易。另一次手动对照中，官方接受离线写入后再加入原账本，全量查询触发 MultipleResultsFound。该 500 未列为期望行为。

## 已知差异

1. 接受邀请的 editor 在本轮官方账本列表场景显示 owner。Go 返回实际角色。该现象不足以证明官方授予额外权限。
2. 新账本只上传含一笔 11 元交易的 ledger_snapshot，官方全量重建返回 home 和零笔，Go 保留名称和交易。仅验证了这一组输入。
3. 请求他人账本的附件时，官方返回 403，Go 隐藏文件存在性并返回 404。两端均拒绝访问，测试分别断言状态码。
4. 成员创建交易后，所有者只修改金额。在写入回执、断线重试和延迟编辑冲突的 winner.payload 中，官方保留旧的 updatedByUserId，Go 保留创建人并记录实际编辑人。测试严格限定这三个场景和一个字段。官方 [合并补丁](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/routers/sync/push.py#L422-L436) 后[仅在编辑者字段为空时补入当前用户](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/routers/sync/push.py#L535-L538)。

### 源码依据

- 官方 [sync/ledgers](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/routers/sync/ledgers.py#L53-L61) 将 owner 写死。[read/ledgers](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/routers/read/ledgers.py) 计算实际角色。这更符合展示错误的特征。
- [官方架构说明](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/docs/SYNC_ARCHITECTURE.md#L25-L33) 已弃用整本快照作为写入源。[push](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/src/routers/sync/push.py#L560-L572) 只对逐项变更更新查询表。接受旧快照但无法通过 full 还原属于旧协议兼容风险。Go 保留导入支持，正常同步优先逐笔上传。


官方 Flutter Provider 仍有[文件上传](https://github.com/TNT-Likely/BeeCount/blob/1d800a33d87ac6422af99677b9e0d6047a04335e/packages/flutter_cloud_sync/lib/src/providers/beecount_cloud_provider.dart#L2123-L2164)和[删除](https://github.com/TNT-Likely/BeeCount/blob/1d800a33d87ac6422af99677b9e0d6047a04335e/packages/flutter_cloud_sync/lib/src/providers/beecount_cloud_provider.dart#L2197-L2226)路径会发送 ledger_snapshot，成功判断依赖 HTTP 状态。代码存在不能证明 App Store 版本的日常记账会走该路径。保留兼容入口，正常增量同步优先，已有逐笔交易或预算变更时拒绝整本覆盖。

双账号月统计中，月初前一秒的 30 元未计入当月。编辑者 8.50 元、所有者 7 元，两端结果一致。脚本单列已知差异，若官方修复也允许正确结果。

## 已知边界及上线前验证

1. 本机没有使用 iOS 模拟器或实体手机。通过服务端回放验证协议和断线补拉，真机验证暂缓。iOS 后台唤醒、钥匙串、系统证书信任和 UI 仍无法由服务端证明。邀请码可用，分享链接仍是相对路径。
2. 仅支持新建云端周期规则，不支持迁移本地历史规则和交易。迁移请求返回 422。不要在手机和云端同时设置相同任务。未验证全部交易模板字段或多时区长期调度。汇率代理未开启，按客户端约定返回 404，由 App 选择其他来源。
3. 二次验证已做服务端双端测试，未用真机验证。未覆盖完整分类树变更、所有错误响应、个人设置的跨端实时推送及历史数据迁移。REST 的 base_change_id 仅回显，跨账本移动和周期规则分别检查交易版本和规则版本。JSON 请求上限 4 MiB。
4. 已用临时证书验证 HTTPS/WSS，注册默认关闭，登出同时撤销该会话的访问和刷新凭证。各部署环境仍需单独验证自己的历史数据和备份任务。详见 [本地验证](OPERATIONS.md)。
