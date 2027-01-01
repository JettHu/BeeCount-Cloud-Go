# MCP 工具清单

读写令牌可见工具共 55 个官方工具、57 个 Go 工具，55 个同名。仅比较顶层参数名和必填集合。行为差异见 [MCP 审查](MCP_REVIEW.md)。

| 同名工具 | 官方必填 | Go 必填 | 仅官方参数 | 仅 Go 参数 |
|---|---|---|---|---|
| `analyze_transactions` | `ledger_id` | `ledger_id` | 无 | 无 |
| `apply_classification_rule` | `expected_revision`、`rule_id` | `expected_revision`、`rule_id` | 无 | 无 |
| `create_category` | `name` | `name` | 无 | 无 |
| `create_transaction` | `amount` | `amount` | 无 | `operation_id` |
| `create_transactions` | `transactions` | `transactions` | 无 | 无 |
| `delete_transaction` | `sync_id` | `sync_id` | 无 | 无 |
| `execute_classification_preview` | `preview_id` | `preview_id` | 无 | 无 |
| `execute_import_plan` | `expected_revision`、`plan_id` | `expected_revision`、`plan_id` | 无 | 无 |
| `export_transactions` | `ledger_id` | `ledger_id` | 无 | 无 |
| `get_account_balances` | 无 | 无 | 无 | 无 |
| `get_active_ledger` | 无 | 无 | 无 | 无 |
| `get_analytics_summary` | 无 | 无 | 无 | 无 |
| `get_bookkeeping_context` | 无 | 无 | 无 | 无 |
| `get_ledger_stats` | 无 | 无 | 无 | 无 |
| `get_net_worth_history` | 无 | 无 | 无 | 无 |
| `get_operation` | `operation_id` | `operation_id` | 无 | 无 |
| `get_transaction` | `sync_id` | `sync_id` | 无 | 无 |
| `get_workflow_record` | `record_id` | `record_id` | 无 | 无 |
| `link_transaction_source` | `ledger_id`、`source`、`sync_id` | `ledger_id`、`source`、`sync_id` | 无 | 无 |
| `list_accounts` | 无 | 无 | 无 | 无 |
| `list_attachments` | `ledger_id` | `ledger_id` | 无 | 无 |
| `list_budgets` | 无 | 无 | 无 | 无 |
| `list_categories` | 无 | 无 | 无 | 无 |
| `list_changes` | `ledger_id` | `ledger_id` | 无 | 无 |
| `list_ledger_members` | `ledger_id` | `ledger_id` | 无 | 无 |
| `list_ledgers` | 无 | 无 | 无 | 无 |
| `list_operations` | `ledger_id` | `ledger_id` | 无 | 无 |
| `list_tags` | 无 | 无 | 无 | 无 |
| `list_transaction_sources` | `ledger_id`、`sync_id` | `ledger_id`、`sync_id` | 无 | 无 |
| `list_transactions` | 无 | 无 | 无 | 无 |
| `list_workflow_records` | `kind`、`ledger_id` | `kind`、`ledger_id` | 无 | 无 |
| `manage_account` | `action`、`ledger_id` | `action`、`ledger_id` | 无 | 无 |
| `manage_budget` | `action`、`ledger_id` | `action`、`ledger_id` | 无 | 无 |
| `manage_category` | `action`、`ledger_id` | `action`、`ledger_id` | 无 | 无 |
| `manage_ledger` | `action` | `action` | 无 | 无 |
| `manage_recurring_rule` | `action`、`ledger_id` | `action`、`ledger_id` | 无 | 无 |
| `manage_tag` | `action`、`ledger_id` | `action`、`ledger_id` | 无 | 无 |
| `parse_and_create_from_text` | `text` | `text` | 无 | 无 |
| `parse_receipt` | `file_id` | `file_id` | 无 | 无 |
| `preview_import` | `candidates`、`ledger_id` | `candidates`、`ledger_id` | 无 | 无 |
| `preview_import_file` | `file_id` | `file_id` | 无 | 无 |
| `preview_text_transactions` | `ledger_id`、`text` | `ledger_id`、`text` | 无 | 无 |
| `read_attachment` | `file_id` | `file_id` | 无 | 无 |
| `reconcile_account` | `account_id`、`actual_balance`、`at`、`ledger_id` | `account_id`、`actual_balance`、`at`、`ledger_id` | 无 | 无 |
| `retry_operation` | `operation_id` | `operation_id` | 无 | 无 |
| `run_due_recurring_rules` | `ledger_id` | `ledger_id` | 无 | 无 |
| `save_classification_rule` | `data`、`ledger_id` | `data`、`ledger_id` | 无 | 无 |
| `save_reconciliation_checkpoint` | `account_id`、`actual_balance`、`at`、`ledger_id`、`source_system` | `account_id`、`actual_balance`、`at`、`ledger_id`、`source_system` | 无 | 无 |
| `save_review_item` | `data`、`ledger_id` | `data`、`ledger_id` | 无 | 无 |
| `search` | `q` | `q` | 无 | 无 |
| `undo_import_plan` | `expected_revision`、`plan_id` | `expected_revision`、`plan_id` | 无 | 无 |
| `unlink_transaction_source` | `ledger_id`、`reference_id` | `ledger_id`、`reference_id` | 无 | 无 |
| `update_budget` | `amount`、`budget_id` | `amount`、`budget_id` | 无 | 无 |
| `update_transaction` | `sync_id` | `sync_id` | 无 | 无 |
| `upload_attachment` | `content_base64`、`file_name` | `content_base64`、`file_name` | 无 | 无 |

## 仅官方提供的工具名称（0）


## 仅 Go提供的工具名称（2）

- `get_member_stats`
- `list_members`
