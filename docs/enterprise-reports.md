# 企业报表 API

所有接口位于 `/api/v1/`，需要登录令牌。查询参数必须包含 `enterprise_id` 和 `book_id`，可选 `from`、`to`（`YYYY-MM-DD`，UTC）、`subject_id`、`department_id`、`project_id`。

## 查询

`GET /api/v1/reports/query.json`

返回已入账凭证分录，以及科目余额、收支、部门和项目汇总。服务端会验证当前用户是否为企业有效成员、账套是否属于该企业，并只读取 `POSTED` 且未删除的凭证。

## 导出

`GET /api/v1/reports/export.csv`

返回 UTF-8 CSV 台账，金额使用账套最小货币单位整数。成功导出会追加一条 `export/csv` 审计日志；日志写入失败时接口返回错误，避免产生无审计导出。

报表不读取旧交易列表、费用草稿或未入账凭证。前端筛选仅用于缩小结果，不能扩大当前企业或账套范围。

## 收支口径

收入和支出报表按会计科目的显式 `class`（`income`、`expense`）分类，不根据借方或贷方方向推断。资产、负债和权益科目也有各自的正常借贷方向，不能据此当作收入或支出。
