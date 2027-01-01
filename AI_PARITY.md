# AI 与知识库对齐评估

依据 [官方 Python 服务 390e2b9](https://github.com/TNT-Likely/BeeCount-Cloud/tree/390e2b91786e14d6624f938cce2bb98b41bbcab7/src) 的 routers/ai、routers/admin.py 及 services/ai。八项均已接入 Go 服务。模型功能和文档知识库分别需要显式启用。

| 接口（省略 /api/v1） | 官方数据流 | Go 验收重点 |
|---|---|---|
| POST ai/discover-models | 使用请求中的地址和凭证查询模型列表 | 限定服务商地址，凭证按用户隔离，验证响应格式及超时 |
| POST ai/test-provider | 发送样例请求验证模型连接 | 使用合成样例，区分连接、授权和响应错误 |
| POST ai/parse-tx-text | 文本、分类层级、账户、币种、语言和提示词交给文本模型，返回交易草稿 | 先验证账本权限，校验金额与引用，禁止自动入账 |
| POST ai/parse-tx-image | 图片及类似账本上下文发给视觉模型，返回草稿与 image_id，原图暂存 30 分钟 | 限制图片类型与大小，缓存隔离，过期回收，确认后才转附件 |
| GET ai/docs-index/status | 查询用户可见的文档索引状态 | 禁用时清楚报告不可用，默认不联网 |
| GET admin/rag/status | 运维权限读取索引版本与刷新状态，支持 check_latest | 区分本地状态与联网检查 |
| POST admin/rag/refresh | 管理员更新中英文 SQLite 文档索引并校验模型和语料信息 | 可信来源、限长、校验后原子切换，失败保留旧版 |
| POST ai/ask | 问题发送给服务端配置的嵌入模型，本地混合检索官方文档，问题与命中片段发给聊天模型，SSE 返回 chunk、sources、done 或错误 | 测试断流、取消、引用及无结果。无需把家庭交易表交给模型 |

## 启用

缺省关闭，登录后请求表中前四个接口会收到 HTTP 503 和 AI_DISABLED。关闭时不初始化模型客户端，不会将请求发往上游。要启用，在服务进程的环境中设置以下变量，替换示例地址后重启。

```sh
BC_AI_ENABLED=1
BC_AI_BASE_URLS=https://models.example.org/v1
```

地址包含 API 前缀，用逗号分隔多个地址。仅允许 HTTPS 或本机回环 IP 上的 HTTP，忽略末尾斜杠。启用时地址列表为空或格式无效会导致启动失败。模型请求不跟随重定向，不使用环境代理。只填受信任的服务地址，避免允许可以转发到任意目标的网关。

连接测试接收 provider 和 capability，模型发现接收 baseUrl 与 apiKey。两者都不保存凭证。解析从当前账号的 profile/me 读取 ai_config.providers 和 ai_config.binding。为文本和图片配置 textProviderId 和 visionProviderId，按需指定 textModelId 和 visionModelId。也支持服务商的 textModel、visionModel 和 savedModels。服务端不提供共享密钥。

用户保存到 ai_config 的 API 密钥随现有个人设置以明文 JSON 存入 SQLite，本人可通过个人设置读取。停用 AI 不会删除已存设置。应限制数据库和单账本以外的整机快照访问权限，使用独立限额密钥，避免将密钥写进代码、日志及示例。配置中的基址必须与允许名单匹配。密钥以 Authorization 请求头传输。

## 数据与限制

- 发送用户输入的文本或完整原图、语言、当前时间、本位币、分类名称与层级、可选账户名称与币种。不会主动添加交易历史、余额或账户卡号。截图本身可能含这些信息，提交前请自行遮挡。指定账本时要求所有者或编辑者权限，剔除隐藏账户及编辑者不应看到的账户。
- 解析仅返回交易草稿。分类、账户、日期、币种和金额仍需人工核实。文本最多 5000 字符。图片限 JPEG、PNG、WebP、GIF，最多 5 MiB。提交图片使用 multipart 的 image 字段。原图缓存绑定用户和指定账本，30 分钟过期，重启丢失。单用户 10 MiB，全局 24 MiB 或 128 项。
- 确认时在批量创建接口传 attach_image_id。附件和交易同一事务写入，失败允许重试。缓存过期、已消费或不匹配时沿用官方行为，交易仍可保存但 attachment_id 为空。网络重试应复用 Idempotency-Key。
- 当前支持兼容 /models、/chat/completions、/audio/transcriptions 的服务。模型发现最多 5 页，能力标签采用通用推断。未逐家复刻官方内置服务商目录、专有协议、思考参数和自定义提示词。解析遇到不兼容的 JSON 参数或无法解析的内容时最多重试一次，可能产生额外计费。每个用户每条 AI 路由每分钟最多 30 次，进程内最多 4 个并发请求。
- 差分使用模拟服务和合成账本，检查成功响应、错误码、草稿规范化、附件确认和隔离。忽略耗时、请求 ID 及具体错误文案。Go 不返回模型错误原文。测试未衡量真实模型的识别准确率或各厂商兼容性。

## 可选文档问答

关闭时，具备相应权限的用户查询状态会得到 `source=disabled`，即使指定 `check_latest=true` 也不会联网。问答与管理员刷新返回 503 和 AI_DISABLED。关闭不会删除已有磁盘缓存，也不会把索引载入内存。

在上面的 AI 配置之外，按部署环境设置以下变量。示例地址需要替换。通过服务的私有环境文件注入 EMBEDDING_API_KEY，勿提交真实凭证。

```sh
BC_RAG_ENABLED=1
RAG_INDEX_SOURCE_URL=https://docs.example.org/index
EMBEDDING_BASE_URL=https://embedding.example.org/v1
EMBEDDING_MODEL=BAAI/bge-m3
```

1. 索引目录必须可信，提供 docs-index.hash、docs-index.zh.sqlite 和 docs-index.en.sqlite。hash 只标记版本，无签名验证。每种语言文件上限 64 MiB、5 万段。模型须与索引元数据匹配。缺少嵌入地址或密钥时仍可维护索引，但无法问答。
2. 重启后，管理员通过 Web 会话调用 POST /api/v1/admin/rag/refresh。检查响应的 last_error 和 corpus_hash。即使刷新失败，状态响应也可能是 200。普通运维会话可读管理状态，登录用户可查用户状态。两处指定 check_latest=true 只检查远端版本。当前无内置语料和定时下载。
3. 首次加载后缓存保存在数据目录的 docs-cache 下，重启复用。更新时两代索引可能同时占用内存。任一语言校验失败保留上一代。关闭后若要清除缓存，在停机时仅移除 docs-cache 目录。
4. 用户配置允许名单中的聊天模型，未绑定聊天模型时回退到文本绑定。问题最长 1000 字符，会发送给服务端配置的向量模型，再和最多四段文档一同发给用户配置的聊天模型。两次请求均可能计费。不会主动读取交易、账户或余额，请勿在问题中粘贴敏感信息。

运行 `python3 docs_diff.py` 使用合成双语索引和本地模拟服务比较响应。旧索引按向量检索。带 chunks_fts 的索引使用 Go 三元组分词、BM25 和倒数排名融合，分词与并列顺序可能与 SQLite FTS5 不同。双端样本验证了向量检索和来源顺序，混合检索另用 Go 单测。流式聊天要求兼容 OpenAI 的 data 事件和 [DONE] 标记。断流报错，客户端断开时取消上游请求。向量服务返回 503 时，参考 Python 版本返回 500，Go 统一返回 503 和 AI_EMBEDDING_UNAVAILABLE。
