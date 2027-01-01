# Linux 单机部署

适用目标为 Debian 12 同类的 Linux 主机，使用 systemd 252 或更高版本、useradd 和可执行的原生 Go 二进制文件。无容器依赖。安装器只管理本机 beecount-go 命名空间，不配置防火墙、域名或反向代理。以下操作均在目标机本地执行。只在可信、经过审核的版本目录中使用管理员权限。

## 安装

已按[下载指南](../RELEASE.md)校验并解压的用户，进入解压目录执行以下命令，将版本号替换为实际标签。完成后直接进入下方的管理员配置步骤。

```sh
sudo ./beecount-go install v0.1.0
sudo systemd-analyze verify beecount-go.service beecount-go-backup.service beecount-go-backup.timer
```

### 可选的源码安装

使用与目标主机架构和 libc 兼容的构建环境。需要 Go 1.27.5 或相容工具链和 C 编译器。二进制已内嵌三个单元文件及默认配置。

```sh
go test ./...
CGO_ENABLED=1 go build -trimpath -o trial .
BC_TEST_BINARY="$PWD/trial" go test -count=1 ./deploy
sudo ./trial install v1
sudo systemd-analyze verify beecount-go.service beecount-go-backup.service beecount-go-backup.timer
```

安装创建独立系统用户、随机 JWT 密钥和单元，执行 daemon-reload。默认**不启动、不设开机自启、不启用备份**。同名用户、目录、配置和单元发生冲突时，先查明原因，避免删除已有数据。失败的安装可能留下部分文件，需要检查后再处理。

| 位置 | 内容 |
|---|---|
| /opt/beecount-go/releases/ | 各版本程序、单元文件 |
| /opt/beecount-go/current 和 previous | 当前与上一个版本链接 |
| /etc/beecount-go/ | server.env、backup.env、jwt 和可选凭证 |
| /var/lib/beecount-go/ | 独立数据库目录 |
| /var/backups/beecount-go/ | 本地加密副本 |
| /var/lib/beecount-go-remote/ | 可选的 rclone 配置，允许刷新令牌 |

首次启动前选择空库或放入经验证的 Go 版数据库。服务会自动创建不存在的数据库。恢复时先停写并按[恢复步骤](../BACKUP.md)生成新库，确认目标为空再安装单个已关闭且无待合并 WAL 的 beecount.sqlite。文件归 beecount-go 用户和组，权限 0600。不要指向旧服务的数据目录。

新建服务可在首次启动前用服务账号创建管理员。以下 Bash 示例从终端隐藏读取密码，邮箱请替换为自己的地址。若已有管理员或同名用户，命令会拒绝执行。

```bash
sudo -v
read -r -s -p "Admin password > " pass
echo
printf '%s' "$pass" | sudo -n -u beecount-go /opt/beecount-go/current/beecount-go init-admin /var/lib/beecount-go admin@example.org
unset pass
```

编辑 /etc/beecount-go/server.env。默认只绑定 127.0.0.1:18080，注册关闭。空库需要注册时，仅在隔离的回环环境临时设置 BC_ALLOW_REGISTRATION=1，创建用户后恢复为 0 并重启。不要将注册开放的接口代理到公网。JWT 文件由 systemd LoadCredential 提供，不在环境变量或命令行传入密钥内容。

```sh
sudo systemctl start beecount-go.service
curl --fail http://127.0.0.1:18080/api/v1/version
sudo systemctl enable beecount-go.service
```

可选 TLS 直连时，把 [TLS 示例](tls.conf.example) 安装为 /etc/systemd/system/beecount-go.service.d/tls.conf，将证书链 cert.pem 与配套私钥 key.pem 放入 /etc/beecount-go/，仅 root 可读。使用明确的 BC_BIND 地址和未占用的非特权端口，执行 daemon-reload 后重启。证书更新后也需重启。非回环地址要求 TLS 且注册关闭。TLS 不负责访问控制或证书续期，测试阶段可一直使用回环监听。

## 每日备份

按 [备份说明](../BACKUP.md) 准备 age 公钥和可选的 rclone。将公钥文件放到 /etc/beecount-go/recipient。只在受信恢复设备保存私钥。编辑 backup.env 选择独立实例名和保留数。默认只保留本地加密文件。若启用远端，将独立的 rclone.conf 放在远端配置目录，所有者 beecount-go，模式 0600，按示例设置 REMOTE_ARGS。手动验证成功后再启用 timer，避免同时使用 cron。

```sh
sudo systemctl start beecount-go-backup.service
sudo journalctl -u beecount-go-backup.service -n 20
sudo systemctl enable --now beecount-go-backup.timer
systemctl list-timers beecount-go-backup.timer
```

默认每天主机时间 04:15，Persistent=true 可能在启用时补跑。缺少公钥或数据库时单元会跳过，必须确认日志和恢复结果。通过 systemctl edit 管理时间或资源限制，勿直接修改受管单元。可选私有配置和 drop-in 不属于发行包。

## 升级与回滚

**数据库初始格式为 BCCG V1。** 首次部署使用独立空目录。升级前先停写、备份并验证恢复。回退时使用匹配的数据库、JWT 密钥和程序。详见[大账本恢复](../OPERATIONS.md)。

升级前验证备份、磁盘、数据库向后兼容性，并避开备份窗口。每次升级使用新的版本标识。用新版本二进制执行 upgrade，安装的是该文件自身。

```sh
sudo ./trial upgrade v2  # 预编译包使用 ./beecount-go 和新版本标签
sudo systemctl status beecount-go.service
sudo /opt/beecount-go/current/beecount-go rollback
```

最后一条只在需要回滚时使用。运行中会有短暂重启。升级和回滚以文件锁串行执行，原子切换程序链接并更新受管单元。原本运行时，等待 systemd 收到 READY=1 并检查活动状态；切换失败会尝试恢复旧版。原本停止时保持停止，不验证新版能否启动。手动回滚交换当前和上一版。单元模板或 timer 变化后需另行确认调度和自启设置。

回滚只切换程序和受管单元，不回退 SQLite、凭证、配置或新写入的数据。数据库格式不向后兼容时，需提前另做停写和恢复安排。进程启动后的业务故障、断电、中断或旧版同样无法启动都需要人工检查。旧版本目录不会自动清理。
