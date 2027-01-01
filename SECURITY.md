# 安全与隐私 · Security and privacy

不要在公开 issue、PR 或截图里放入账本、备份、登录令牌、个人邮箱、服务器地址、WebSocket 查询串或密钥。误发凭据后应立即撤销或轮换受影响的凭据。轮换 JWT 前先检查 [TOTP 恢复要求](BACKUP.md)。

若 GitHub 的 Security 页面提供私密报告入口，请从那里联系维护者。若没有入口，只请求维护者提供私密渠道，确认渠道前不要发布技术细节。初次报告请说明受影响的版本、部署方式、影响范围和使用虚构数据的复现步骤。

Use GitHub private vulnerability reporting if available. Otherwise ask the maintainer for a private channel without disclosing details. Include the affected revision, deployment model, impact and a minimal synthetic example. Never attach real ledgers, backups, tokens, keys, personal information or unredacted URLs. Revoke exposed credentials promptly and review TOTP recovery requirements before replacing a JWT secret.
