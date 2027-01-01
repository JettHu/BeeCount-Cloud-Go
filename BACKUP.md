# 每日加密备份与恢复

备份校验和恢复支持 BCGO 格式 1 和 2。恢复到新目录后，服务首次打开格式 1 数据库时会在事务中升级到格式 2。请保留升级前的加密快照和配套密钥，旧程序无法直接打开格式 2。远端路径中的 `BeeCount-Go-v1` 沿用原备份目录名，与数据库版本无关。

适用于 Go 版数据库。其他格式不能直接还原。备份工具为独立的短时进程，使用内嵌的 age 库，需要类 Unix 系统和支持硬链接的本地文件系统。备份目录权限设为 0700。可选的远端复制需要 rclone。首次使用先在测试环境验证恢复。

## 启用二次认证前

在受信设备的加密存储中独立保存原始 JWT_SECRET（systemd 安装为 /etc/beecount-go/jwt），与 age 私钥分开保管。数据库快照不包含这个密钥。age 私钥用于解开备份文件，原 JWT 密钥用于解开 Go 服务的 TOTP 秘钥并核验恢复码。不要把任一密钥放入 Git、日志或明文云盘。

恢复时先停服，恢复匹配的数据库和 JWT 文件并保留原有访问权限，再启动。新安装自动生成的 JWT 文件不能代替原件。如果已启用的 TOTP 无法解密，服务会拒绝启动。请勿直接更换密钥。回退到旧快照可能同时恢复当时有效的会话和恢复码，应在隔离环境复核后再开放访问，重新生成恢复码并撤销不再信任的会话。

## 定时备份

1. 在可信恢复设备用 `age-keygen -o recovery.agekey` 生成密钥，或使用已有的密钥对。运行 `age-keygen -y recovery.agekey > recipient` 导出公钥。备份机仅需 recipient。将私钥和其他恢复凭证保存在服务器之外，保留可用的离线副本。
2. 将服务数据、备份和配置放在仓库外。备份账号需要读取数据库和 WAL，并可在备份目录创建仅自己可访问的子目录。配置文件只允许该账号访问。rclone 的 OAuth 配置可能需要令牌刷新写权限。每个实例使用独立的实例名和存储路径。
3. 按环境修改 [用户 crontab 模板](backup.cron.example) 中的路径、实例名和远端名。先在该用户下手动运行命令，再添加这条调度规则。仓库不会自动安装定时任务。默认示例为主机当地时间每天 04:15。只使用本地加密备份时同时省略 --remote 和 --config。

```sh
./trial backup create --data "$DATA_DIR" --store "$BACKUP_DIR" \
  --instance primary --recipient "$RECIPIENT_FILE" \
  --remote archive --config "$RCLONE_CONFIG"
```

- 数据源为 DATA_DIR 中的 beecount.sqlite。SQLite VACUUM INTO 在线快照包含已提交的 WAL 数据，头像、票据等附件都在同一数据库。校验数据库、外键、非空用户表与每个附件的长度和 SHA-256 后压缩加密。JWT 密钥、TLS、程序和部署配置需要另行管理。
- 本地密文为 `<store>/<instance>/YYYY-MM-DD.sqlite.gz.age`，同目录有校验文件。快照与压缩阶段会在私有临时目录中短暂写入明文。应使用受保护的存储并预留快照、压缩、密文及回读空间。异常断电后检查残留临时文件。
- 同一实例使用非阻塞文件锁。同日重跑会校验并复用首次成功生成的密文。切换数据源或收件人时使用新实例名。默认本地保留 7 份，可用 --keep 调整，最低 2 份。只在所选目标验证成功后轮换本地副本。
- 传入 rclone 远端名称（不带冒号）时，远端路径为 `archive:BeeCount-Go-v1/primary/YYYY-MM-DD.sqlite.gz.age`。使用 immutable 复制并下载回读核对密文 SHA-256。不会主动删除远端文件，需另行监控容量。可使用 Google Drive 或其他支持读写的 rclone 存储。
- 任何校验失败都会以非零状态退出。请监控任务状态和最近一次成功时间。rclone 自动重试，同日可重跑命令。跨日不会自动补传前一天失败的副本。错过任务的普通 cron 主机不会自动补跑。

## 恢复到空目录

在可信恢复设备上下载指定日期的密文。也可直接使用本地副本。以下命令只接受 Go 版备份。

```sh
rclone --config "$RCLONE_CONFIG" copyto \
  "archive:BeeCount-Go-v1/primary/$DAY.sqlite.gz.age" "$CIPHER" --immutable
./trial backup verify --cipher "$CIPHER" --identity "$IDENTITY_FILE"
./trial backup restore --cipher "$CIPHER" --identity "$IDENTITY_FILE" --target "$EMPTY_DIR"
```

可单独用 `./trial doctor --data "$DATA_DIR"` 检查已初始化且有用户的数据库。恢复会先验证 age、gzip、SQLite、外键与附件，再将单个数据库文件发布到空目录。原库保持不变。请在隔离环境核对账本、成员权限、收支与附件，再安排停写及切换。恢复旧快照会回退设备和会话状态，切换前应按部署策略重新处理会话凭证。

## 本地回归

先 `go build -o trial .`，将 age、age-keygen、rclone 加入 PATH，运行 `python3 backup_test.py`。测试只使用临时服务、临时密钥和指向临时目录的 rclone alias，无需云账号。

## Web 管理与 CLI 的边界

单账本的 `/api/v1/admin/backups/` 和整机的 `/api/v1/admin/backup/` 是两组独立接口。双端测试使用一次性目录及 rclone 的 local 后端。Go 和 Python 的整机归档格式不互通。

### 单账本

账本所有者或编辑者可上传数据库文件或快照。数据库文件作为不透明附件保存，服务不会将其作为可执行数据库打开。二进制上限 64 MiB，JSON 请求上限 4 MiB。当前实现将这些内容存入主库，重复上传会增加数据库体积，尚无自动清理策略。删除账本时一并清除。

Web 的 create 操作从当前投影生成快照，包含逐笔变更。恢复仅允许当前所有者使用本人创建的快照。校验摘要、账本标识、交易及预算后，在事务中替换交易和预算、更新账本信息、追加同步变更。用户级账户和分类、附件原件、成员关系不随单账本回滚。外部上传的交易按恢复者归属，服务端生成的快照保留原有记账人。恢复前应保留当前版本，并先让设备完成同步。恢复时刻及之前的交易和预算补传会被拒绝，避免离线设备重新写回已经撤回的记录。该判断依赖设备时间。

### 整机任务

默认不开启。服务进程需要两个环境变量，分别指向专用 0700 目录和 age 公钥文件。以下均为示例路径，配置目录权限时应同时检查 systemd 的写入限制。

```sh
BC_BACKUP_STORE=/var/lib/beecount-go/managed-archives
BC_BACKUP_RECIPIENT=/etc/beecount-go/recipient
# 以下两项仅供可选的预配置远端使用
BC_BACKUP_RCLONE_CONFIG=/etc/beecount-go/backup-rclone.conf
BC_BACKUP_REMOTES=archive,secondary
```

- 使用 local 目标写到同一个专用目录。创建多个 local 目标不会产生异地副本。使用 alias 时，目标名必须与允许名单中的 rclone 名称一致，config 为空对象。先在服务端配置该名称。Web 不接收云端凭证、自选目录或恢复口令。reveal 和导出只提供无密钥信息，导出文本不能取代原始 rclone 配置。
- Go 固定使用 age 公钥加密，SQLite 快照始终含附件。官方 Web 中口令加密、直接编辑服务商凭证和排除附件等选项不适用。服务端拒绝不支持的配置。任务状态通过 HTTP 查询，未接入官方备份进度 WebSocket。
- 单实例使用五段 UTC cron，例如北京时间每日 04:15 对应 `15 20 * * *`。星期用英文名称或星号，不同时限制日期和星期。约每 15 秒检查一次，手动与自动任务互斥。进程中断后未完成任务标为失败，逾期计划合并为一次执行。请避免与相同用途的外部 cron 重复调度。
- 远端路径为 `BeeCount-Go-v1/managed/<UUID>.sqlite.gz.age`。上传后回读校验。保留天数仅清理同计划的本地历史归档，且仅在新任务全部成功后进行。远端生命周期由操作者管理。有任务历史引用的目标暂不可删除。
- prepare-restore 的 done 表示已校验并暂存密文。返回的 extracted_path 是专用目录下的相对文件名。删除准备记录只移除暂存文件。恢复准备不解密、不覆盖在线数据库。完整恢复仍在可信设备使用上面的 CLI 和私钥完成。重启还原的数据库前检查原计划与环境变量，避免触发过期任务。
