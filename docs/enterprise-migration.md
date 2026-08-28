# 企业账套迁移

迁移命令：

```bash
ezbookkeeping database migrate --backup-dir /opt/ezbookkeeping/backups
```

执行前停止应用写入。命令会先复制 SQLite 文件，再在同一个事务中创建默认企业、默认账套、科目、凭证和迁移标记。

每次运行会写入 `migration_run`：

| 字段 | 含义 |
| --- | --- |
| `batch_id` | 16 字节随机生成的迁移批次号 |
| `source_database_version` | 迁移前 SQLite `PRAGMA user_version` |
| `target_database_version` | 当前目标标识 `enterprise-accounting-v1` |
| `status` | `started`、`completed` 或 `failed` |
| `started_unix_time` / `finished_unix_time` | UTC Unix 时间戳 |

CLI 日志会输出批次号、源版本、目标版本和备份路径。迁移失败时业务数据事务回滚，`migration_run` 保留 `failed` 记录，错误行写入 `<backup>.errors.json`（或 `--error-report` 指定的路径）。

验证迁移实现：

```bash
go test ./pkg/migration -count=1
```
