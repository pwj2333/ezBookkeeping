# Enterprise Expense Templates

费项模板用于快速创建费用明细，所有请求必须携带 `enterprise_id` 和 `book_id`，服务端会校验成员身份、权限及可直接记账的会计科目。

## API

- `POST /api/v1/expense-templates/add.json`
- `POST /api/v1/expense-templates/update.json`
- `POST /api/v1/expense-templates/delete.json`
- `GET /api/v1/expense-templates/list.json`

模板 `visibility`：`1` 为私有（仅创建者可见和维护），`2` 为企业共享（账套内成员可见）。删除为软删除，不会清除历史审计记录。金额使用账套最小货币单位，税率使用基点（例如 13% 为 `1300`）。
