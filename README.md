# BeeCount-Cloud-Go

[English](README.en.md) · [Linux 部署](deploy/README.md) · [备份与恢复](BACKUP.md) · [兼容矩阵](COVERAGE.md) · [参与开发](CONTRIBUTING.md)

BeeCount-Cloud-Go 是一个兼容蜜蜂记账客户端的非官方服务端，适合想在一台服务器上管理个人和家庭账本的用户。每位成员用自己的账号登录，通过邀请加入共享账本。交易、成员权限、同步记录和附件保存在同一个 SQLite 数据库中。

一个 Go 可执行文件负责 HTTP API、WebSocket 实时通知、备份和恢复。运行服务无需 Docker、外部数据库或 Python。你需要自行管理服务器、HTTPS 证书和备份。

## 适合你的使用方式吗？

| 需求 | 支持范围 |
|---|---|
| 手机多人记账 | 成员和角色、交易、预算、附件、增量同步及断线补拉。通知可能合并，客户端何时上传由客户端决定。 |
| 从已有服务迁入 | 只直接打开 BeeCount-Cloud-Go 自己的数据库格式。官方 Python、Workers 和手机本地库不能直接替换服务端文件。 |
| Web 管理 | 提供管理 API，未附带官方 Web 前端。需要自行部署兼容前端。 |
| 扩展 | 支持 MCP 个人令牌和 CSV 导入。AI 与文档问答默认关闭。自动汇率默认访问外部报价源，可关闭。 |
| 多节点高可用 | 设计为单实例、本地磁盘、SQLite WAL。不要让多个服务实例共享同一库。 |

与[官方 Python 服务](https://github.com/TNT-Likely/BeeCount-Cloud/tree/390e2b91786e14d6624f938cce2bb98b41bbcab7)的固定版本对照，147 项 HTTP 操作均有双端成功样本，70 项观察到相同的非 401 客户端错误状态。状态码匹配不能保证字段、权限和全部异常一致。具体差异见[移动端报告](IOS.md)、[AI](AI_PARITY.md)和 [MCP](MCP_REVIEW.md)。

## 直接下载

从 [最新版本](https://github.com/JettHu/BeeCount-Cloud-Go/releases/latest) 下载 Linux 或 macOS 的 amd64、arm64 压缩包及 `SHA256SUMS`。按[下载与校验指南](RELEASE.md)解压后即可运行，无需安装 Go。正式部署请阅读 [Linux 安装说明](deploy/README.md)。

## 在本机试运行

在 Linux 或 macOS 上准备 Go 1.27.5、C 编译器和 OpenSSL。用 Bash 在源码根目录执行以下命令。它会创建独立的临时目录，关闭公开注册和外部汇率请求。保留终端打印的目录路径，里面有本次试用的数据和密钥。

```bash
set -eu
umask 077
CGO_ENABLED=1 go build -trimpath -o trial .
export DATA_DIR="$(mktemp -d)"
export CREDENTIALS_DIRECTORY="$DATA_DIR/credentials"
mkdir "$CREDENTIALS_DIRECTORY"
openssl rand -hex 48 > "$CREDENTIALS_DIRECTORY/jwt"
echo "$DATA_DIR"
read -r -s -p "Admin password (12+ characters recommended) > " pass
echo
printf '%s' "$pass" | ./trial init-admin "$DATA_DIR" admin@example.org
unset pass
PORT=18080 BC_ALLOW_REGISTRATION=0 EXCHANGE_RATE_PROXY_ENABLED=false ./trial serve
```

在另一个终端执行 `curl -fsS http://127.0.0.1:18080/ready`。HTTP 200 表示数据库可访问。用 Ctrl+C 停止。临时目录可能被系统清理，正式使用请按[部署手册](deploy/README.md)配置持久存储和独立系统账号。

## 让家人接入

1. 在服务器安装并创建管理员。为每位成员创建独立账号。可以用兼容的管理前端，或在隔离的回环环境完成注册再关闭注册。
2. 配置手机信任的 HTTPS 地址。反向代理要支持 WebSocket 升级，并保留 `/api/v1/` 和 `/ws`。手机上的 `127.0.0.1` 指向手机自身。
3. 在 iOS 或 Android 客户端的云服务配置中选择 BeeCount Cloud 自托管服务，填写服务根地址，例如 `https://ledger.example.org`，用各自账号登录。菜单名称可能随版本变化。先备份手机上的已有数据。
4. 在一个测试账本中邀请第二位成员。添加一笔测试交易，在另一台设备检查金额和记账人，再验证一次离线重连。确认后再录入正式数据。

## 运维与性能

- **备份**　先在恢复设备生成 age 密钥，只把公钥交给服务器。用 `backup create` 生成在线加密快照，可选 rclone 远端。先在新目录验证一次恢复，再启用每日定时器。数据库备份不含 JWT、TLS 和部署配置。详见[恢复步骤](BACKUP.md)。
- **资源**　Linux x86_64 的一次 5 分钟合成测试中，1,200 次写入和 2,521 次读取消耗 4.21 CPU 秒，服务 RSS 采样峰值 28.54 MiB。未包含真实网络、附件、备份和 AI。请按[测试方法](BENCHMARK.md)评估自己的负载。
- **排查**　连不上先检查 `/ready` 和证书。能同步但收不到实时通知时，检查反向代理是否转发 WebSocket。恢复时出现 503 请查看[恢复并发与临时空间](OPERATIONS.md)。

## 许可与安全

项目原创代码采用 [AGPL-3.0-only](LICENSE)。第三方材料保留各自许可，见[来源说明](RELEASE_REVIEW.md)。[安全报告](SECURITY.md) · [接口与配置参考](REFERENCE.md) · [发行包](RELEASE.md)
