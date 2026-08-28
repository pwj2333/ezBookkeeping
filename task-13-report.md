# Task 13：SQLite 旧数据迁移

## 状态

- [x] 迁移前自动备份 SQLite 文件
- [x] 每个旧用户创建默认企业、默认账套和 owner 成员
- [x] 旧账户映射为 `LEGACY-A-{id}` 会计科目
- [x] 旧分类映射为 `LEGACY-C-{id}` 会计科目
- [x] 旧交易生成已过账凭证和借贷分录
- [x] 转账、收入、支出、余额调整分别生成正确方向的分录
- [x] 记录旧交易 ID（`Voucher.SourceExpenseDocumentId`）和来源映射表
- [x] 单事务执行，失败时回滚
- [x] 使用 `migration_marker` 保证重复执行幂等
- [x] 错误行写入 JSON 报告
- [x] 添加备份、金额、错误报告和分录方向测试

## 使用方式

```bash
ezbookkeeping database migrate
```

数据库路径来自应用配置（`DatabaseConfig.DatabasePath`）。

可选参数：

- `--backup-dir`：备份目录，默认与数据库文件相同
- `--error-report`：错误 JSON 路径；未指定时写入 `<backup>.errors.json`

每次运行都会先创建带 UTC 时间戳的 `.pre-migration-*.bak` 文件。迁移完成后再次运行不会重复创建目标记录；已存在的 marker 会被跳过。

## 映射规则

| 旧数据 | 新数据 |
| --- | --- |
| `User` | `Enterprise` + `Book` + `EnterpriseMember(owner)` |
| `Account` | 账套内 `AccountingSubject`，编码 `LEGACY-A-{accountId}` |
| `TransactionCategory` | 账套内 `AccountingSubject`，编码 `LEGACY-C-{categoryId}` |
| `Transaction` | `Voucher`（编号 `LEGACY-{transactionId}`）及两条 `VoucherLine` |

转账使用来源账户和目标账户两个科目；余额调整在旧记录没有分类时使用账套级 `LEGACY-BALANCE` 科目。账户、分类的软删除状态会保留，以便历史凭证继续引用。

## 注意事项

- 迁移针对 SQLite（`sqlite3` 驱动），执行前请确保应用停止写入数据库。
- 凭证来源字段复用了现有 `SourceExpenseDocumentId` 来保存旧交易 ID；`migration_marker` 保存所有旧表到新记录的精确映射。
- 迁移失败会回滚业务表修改，但备份文件会保留，错误行会写入报告。

## 验证

```bash
go test ./pkg/migration -count=1
go test ./cmd -run '^$'
```
