# Enterprise member management API

All endpoints are under `/api/v1/enterprise-members` and require an authenticated user with an active membership. Listing and write operations require the `member:manage` permission.

- `GET /list.json?enterprise_id=<id>` returns non-deleted members.
- `POST /add.json` accepts `{ "enterprise_id": 1, "uid": 42, "role": "accountant" }`.
- `POST /update.json` accepts `{ "enterprise_id": 1, "uid": 42, "role": "viewer", "status": 1 }`; status `1` is active and `0` is disabled.
- `POST /remove.json` accepts `{ "enterprise_id": 1, "uid": 42 }` and performs a soft delete.

Role codes are the built-in enterprise roles or a non-deleted custom role belonging to the enterprise. The last active owner cannot be disabled, removed, or demoted. Every successful mutation appends an audit log entry with resource `member`.
