# 来源与许可核查

项目原创代码采用 [AGPL-3.0-only](LICENSE)。上游名称用于说明兼容目标。项目许可证不能替第三方重新授权。以下是源码来源和仍需核实的边界。

## 协议与测试

- [BeeCount-Cloud](https://github.com/TNT-Likely/BeeCount-Cloud/tree/390e2b91786e14d6624f938cce2bb98b41bbcab7) 是 HTTP 和 MCP 行为参照。测试从外部目录启动受审查的 Python 版本。Go 服务不捆绑 Python 服务、官方 Web 前端或移动客户端。
- `official_contract.py` 从该版本的 OpenAPI、表定义与迁移文件生成带算法名的 SHA-256 摘要。`golden.py` 用隔离账号生成响应基线。参见[复现步骤](REFERENCE.md)和[覆盖矩阵](COVERAGE.md)。
- 早期对照测试曾从外部 Workers 检出读取用例。现行差分入口为 `parity.py`，不需要 Workers 测试套件。移除测试执行器不等于对历史材料重新授权。

## SQLite 来源

早期数据库定义从 [free-zuike 的 Workers 实现](https://github.com/free-zuike/beecount-cloud-workers/tree/b2d0223e6a301ecb1a12ebf9c0eb9f94d49892ae) 经本地适配后的 SQLite 空库提取。该版本的 [package.json](https://github.com/free-zuike/beecount-cloud-workers/blob/b2d0223e6a301ecb1a12ebf9c0eb9f94d49892ae/package.json) 和 README 标注 MIT，所查文件树中未见独立许可文件。缺少独立文件不能单独证明没有许可，也不能代替对权利人、原始声明和授权范围的确认。

[上游结构审计](https://github.com/free-zuike/beecount-cloud-workers/blob/b2d0223e6a301ecb1a12ebf9c0eb9f94d49892ae/docs/schema-parity-audit.md) 对照官方 1.9.0。该版本附带[旧许可](https://github.com/TNT-Likely/BeeCount-Cloud/blob/4787fae/LICENSE)。官方[许可变更说明](https://github.com/TNT-Likely/BeeCount-Cloud/blob/390e2b91786e14d6624f938cce2bb98b41bbcab7/README.md) 保留 1.12.0 及更早发布版本的许可边界。不能把后来的 AGPL 声明直接套用到早期版本。

当前 [SQLite 定义](internal/store/schema) 按业务模块编写。与初始空库相比，同名表没有忽略空白与大小写后完全相同的建表语句。格式 2 按收件人确认、操作重放和旧交易防重建三种需求设计复合主键表。快照索引增加稳定排序键。同名表中已无列名和顺序均一致的表，也没有同名显式索引。升级程序按格式 1 的名称读取旧数据。结构相似和文本扫描结果均不足以判断权利归属。

## 分发前检查

1. 复核保留的数据库定义及测试材料，区分兼容要求与直接复用的表达。对确有复用的部分，确认授权并保留适用的版权和许可声明。无法确认时先取得书面许可，或按独立需求实现并复核。不要仅靠重命名或清理提交历史处理。
2. 核对候选包中的第三方声明、SQLite 内嵌声明及系统运行库。保留 MCP Go SDK 的 MIT 与 Apache 许可过渡说明、otp 的 NOTICE。参见[构建说明](RELEASE.md)。
3. 核对发布源码、提交和 CI 产物中没有凭据与真实账本。为通过网络使用修改版的用户提供获取对应源码的显著入口，参见 [AGPL 第 13 条](https://opensource.org/license/agpl-3.0)。生产密钥和用户数据必须与源码分开保管。
