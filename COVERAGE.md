# 官方 HTTP 接口覆盖矩阵

官方 147 项，Go 已接入 147 项，双端成功调用 147 项，已接入但缺双端成功样本 0 项，未接入 0 项。其中 138 项在双方均观察到至少一个相同 4xx 状态码。排除 401 后，双方均观察到相同 4xx 的操作有 70 项。

相同状态码可能来自不同的输入，不能代表错误内容或权限规则相同。管理员字段检查范围见 [admin_diff.py](admin_diff.py)，按路由比较本轮成功响应出现的 JSON 字段路径，另有关键值和权限断言。空列表不验证元素字段。

基于 official_contract.json 和人工核对的 go_routes.txt。状态码来自同一次 parity.py。只统计双方均有 2xx 的操作。命中路由不保证所有字段和异常分支一致。空白表示该轮未调用。WebSocket、CLI 和单独的 Go 单元测试不计入。

| 官方方法与路径 | Go 路由 | 官方 HTTP | Go HTTP |
|---|---|---|---|
| `DELETE /api/v1/admin/backup/remotes/{remote_id}` | 已实现 | 204, 401, 403, 409 | 204, 401, 403, 409 |
| `DELETE /api/v1/admin/backup/restores/{run_id}` | 已实现 | 204, 401, 403 | 204, 401, 403 |
| `DELETE /api/v1/admin/backup/schedules/{schedule_id}` | 已实现 | 204, 401, 403 | 204, 401, 403 |
| `DELETE /api/v1/admin/users/{user_id}` | 已实现 | 200, 400, 401, 403 | 200, 400, 401, 403 |
| `DELETE /api/v1/import/{token}` | 已实现 | 200, 401 | 200, 401 |
| `DELETE /api/v1/ledgers/{ledger_external_id}/invites/{code}` | 已实现 | 204, 401 | 204, 401 |
| `DELETE /api/v1/ledgers/{ledger_external_id}/members/{user_id}` | 已实现 | 204, 401 | 204, 401 |
| `DELETE /api/v1/profile/pats/{pat_id}` | 已实现 | 204, 401 | 204, 401 |
| `DELETE /api/v1/write/exchange-rate-overrides` | 已实现 | 200, 401, 404, 422 | 200, 401, 404, 422 |
| `DELETE /api/v1/write/ledgers/{ledger_id}` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `DELETE /api/v1/write/ledgers/{ledger_id}/accounts/{account_id}` | 已实现 | 200, 401 | 200, 401 |
| `DELETE /api/v1/write/ledgers/{ledger_id}/budgets/{budget_id}` | 已实现 | 200, 401 | 200, 401 |
| `DELETE /api/v1/write/ledgers/{ledger_id}/categories/{category_id}` | 已实现 | 200, 401 | 200, 401 |
| `DELETE /api/v1/write/ledgers/{ledger_id}/tags/{tag_id}` | 已实现 | 200, 401 | 200, 401 |
| `DELETE /api/v1/write/ledgers/{ledger_id}/transactions/{tx_id}` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/admin/backup/rclone-config` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/remotes` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/remotes/{remote_id}/reveal` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/restores` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/restores/{run_id}` | 已实现 | 200, 401, 403, 404 | 200, 401, 403, 404 |
| `GET /api/v1/admin/backup/runs` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/runs/{run_id}` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backup/schedules` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/backups/artifacts` | 已实现 | 200, 401, 422 | 200, 401, 422 |
| `GET /api/v1/admin/data-cleanup/scan` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/debug/snapshot/{ledger_external_id}` | 已实现 | 200, 401, 403, 404 | 200, 401, 403, 404 |
| `GET /api/v1/admin/devices` | 已实现 | 200, 401, 403, 422 | 200, 401, 403, 422 |
| `GET /api/v1/admin/devices/online` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/health` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/logs` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/overview` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/rag/status` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/sync/errors` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/admin/users` | 已实现 | 200, 401, 403, 422 | 200, 401, 403, 422 |
| `GET /api/v1/ai/docs-index/status` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/attachments/{file_id}` | 已实现 | 200, 401, 403, 404 | 200, 401, 404 |
| `GET /api/v1/attachments/{file_id}/thumbnail` | 已实现 | 200, 401, 403, 404 | 200, 401, 404 |
| `GET /api/v1/auth/2fa/status` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/devices` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/devices/{device_id}/sync-health` | 已实现 | 200, 401, 403, 404 | 200, 401, 403, 404 |
| `GET /api/v1/ledgers/{ledger_external_id}/invites` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/ledgers/{ledger_external_id}/member-stats` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/ledgers/{ledger_external_id}/members` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/ledgers/{ledger_external_id}/shared-resources` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/ledgers/{ledger_id}/recurring-rules` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/notifications` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `GET /api/v1/profile/avatar/{user_id}` | 已实现 | 200, 404 | 200, 401 |
| `GET /api/v1/profile/mcp-calls` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/profile/me` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/profile/pats` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/exchange-rate-overrides` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/exchange-rates` | 已实现 | 200, 401, 422 | 200, 401, 422 |
| `GET /api/v1/read/ledgers` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/ledgers/{ledger_external_id}` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/accounts` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/annual-story` | 已实现 | 200, 401, 422 | 200, 401, 422 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/budgets` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/budgets/usage` | 已实现 | 200, 401, 404, 422 | 200, 401, 404, 422 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/categories` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/stats` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/tags` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/ledgers/{ledger_external_id}/transactions` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `GET /api/v1/read/summary` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/accounts` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/analytics` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/attachments` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/categories` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/ledger-counts` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/net-worth-history` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/tags` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/transactions` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/read/workspace/transactions.csv` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/sync/full` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/sync/ledgers` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/sync/pull` | 已实现 | 200, 401 | 200, 401 |
| `GET /api/v1/version` | 已实现 | 200 | 200 |
| `GET /api/v1/web-config` | 已实现 | 200 | 200 |
| `GET /healthz` | 已实现 | 200 | 200 |
| `GET /metrics` | 已实现 | 200 | 200 |
| `GET /ready` | 已实现 | 200 | 200 |
| `PATCH /api/v1/admin/backup/remotes/{remote_id}` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `PATCH /api/v1/admin/backup/schedules/{schedule_id}` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `PATCH /api/v1/admin/users/{user_id}` | 已实现 | 200, 400, 401, 403, 404, 409 | 200, 400, 401, 403, 404, 409 |
| `PATCH /api/v1/ledgers/{ledger_external_id}/members/{user_id}` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/profile/me` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/profile/pats/{pat_id}` | 已实现 | 200, 401, 404 | 200, 401, 404 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/accounts/{account_id}` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/budgets/{budget_id}` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/categories/{category_id}` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/meta` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/tags/{tag_id}` | 已实现 | 200, 401 | 200, 401 |
| `PATCH /api/v1/write/ledgers/{ledger_id}/transactions/{tx_id}` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/admin/backup/remotes` | 已实现 | 201, 401, 403, 409 | 201, 401, 403, 409 |
| `POST /api/v1/admin/backup/remotes/{remote_id}/test` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `POST /api/v1/admin/backup/runs/{run_id}/prepare-restore` | 已实现 | 202, 401, 403 | 202, 401, 403 |
| `POST /api/v1/admin/backup/schedules` | 已实现 | 201, 400, 401, 403 | 201, 400, 401, 403 |
| `POST /api/v1/admin/backup/schedules/{schedule_id}/run-now` | 已实现 | 202, 401, 403 | 202, 401, 403 |
| `POST /api/v1/admin/backups/create` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `POST /api/v1/admin/backups/restore` | 已实现 | 200, 401, 403, 404 | 200, 401, 403, 404 |
| `POST /api/v1/admin/backups/upload-db` | 已实现 | 200, 401, 422 | 200, 401, 422 |
| `POST /api/v1/admin/backups/upload-snapshot` | 已实现 | 200, 400, 401, 422 | 200, 400, 401, 422 |
| `POST /api/v1/admin/data-cleanup/clean` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `POST /api/v1/admin/rag/refresh` | 已实现 | 200, 401, 403 | 200, 401, 403, 503 |
| `POST /api/v1/admin/users` | 已实现 | 201, 401, 403, 409 | 201, 401, 403, 409 |
| `POST /api/v1/admin/users/{user_id}/password` | 已实现 | 200, 401, 403 | 200, 401, 403 |
| `POST /api/v1/ai/ask` | 已实现 | 200, 400, 401, 422, 500, 503 | 200, 400, 401, 422, 503 |
| `POST /api/v1/ai/discover-models` | 已实现 | 200, 401 | 200, 401, 503 |
| `POST /api/v1/ai/parse-tx-image` | 已实现 | 200, 400, 401, 413 | 200, 400, 401, 413, 503 |
| `POST /api/v1/ai/parse-tx-text` | 已实现 | 200, 400, 401, 422, 502 | 200, 400, 401, 403, 422, 502, 503 |
| `POST /api/v1/ai/test-provider` | 已实现 | 200, 401, 422 | 200, 401, 422, 503 |
| `POST /api/v1/attachments/batch-exists` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/attachments/category-icons/upload` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/attachments/upload` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/2fa/confirm` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/2fa/disable` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/2fa/recovery-codes/regenerate` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/2fa/setup` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/2fa/verify` | 已实现 | 200 | 200 |
| `POST /api/v1/auth/login` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/logout` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/auth/refresh` | 已实现 | 200 | 200 |
| `POST /api/v1/auth/register` | 已实现 | 200 | 200 |
| `POST /api/v1/devices/{device_id}/revoke` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/import/upload` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/import/{token}/execute` | 已实现 | 200, 401, 410 | 200, 401, 410 |
| `POST /api/v1/import/{token}/preview` | 已实现 | 200, 401, 410 | 200, 401, 410 |
| `POST /api/v1/invites/{code}/accept` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/invites/{code}/preview` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/ledgers/{ledger_external_id}/invites` | 已实现 | 201, 401 | 201, 401 |
| `POST /api/v1/ledgers/{ledger_external_id}/transfer` | 已实现 | 200, 401, 404, 409 | 200, 401, 404, 409 |
| `POST /api/v1/ledgers/{ledger_id}/recurring-rules` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/notifications/read` | 已实现 | 204, 401 | 204, 401 |
| `POST /api/v1/profile/annual-reminder` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/profile/avatar` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/profile/pats` | 已实现 | 201, 401 | 201, 401 |
| `POST /api/v1/sync/push` | 已实现 | 200, 401 | 200, 401, 403 |
| `POST /api/v1/write/ledgers` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/accounts` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/budgets` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/categories` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/tags` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/transactions` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/transactions/batch` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/transactions/batch/delete` | 已实现 | 200, 401 | 200, 401 |
| `POST /api/v1/write/ledgers/{ledger_id}/transactions/batch/move` | 已实现 | 200, 401, 409 | 200, 401, 409 |
| `POST /api/v1/write/ledgers/{ledger_id}/transactions/batch/move/prepare` | 已实现 | 200, 401 | 200, 401 |
| `PUT /api/v1/write/exchange-rate-overrides` | 已实现 | 200, 401, 422 | 200, 401, 422 |
