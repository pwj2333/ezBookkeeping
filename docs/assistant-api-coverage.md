# AI 接口覆盖清单

以 `cmd/webserver.go` 注册的官方 `/api/v1` 接口为准。共 120 个，其中 106 个有 AI 动作入口，14 个属于密码、二次认证或登录协议，保留网页/客户端处理。网页资料更新接口只开放非密码字段。注册保持关闭，不通过 AI 创建用户。

对话只列出已注册的接口。实际可用数量取决于实例功能开关，原有权限和业务校验继续生效。管理员可开启明确指令直接执行。测试会对照官方路由检查遗漏和认证例外。

网页、企微长连接和飞书私聊支持账单预览。单个附件最多 5 MiB，每人同时保留三个临时附件，有效期 24 小时。票据图片发往所配置的视觉模型。更正时模型接收用户指令和部分预览行，两次请求都不开放业务工具。只有在同一会话回复“确认导入”才按最新预览执行。导出的 CSV 和 TSV 会发回原私聊，也可以从网页下载。

## 已接入

| 方法与路径（省略 `/api/v1`） | AI 动作 | 用途 |
| --- | --- | --- |
| `GET /tokens/list.json` | `sessions_list` | 查询登录会话及访问令牌记录；tokenId仅为撤销记录ID，不是访问凭据 |
| `POST /tokens/revoke.json` | `sessions_revoke` | 撤销指定登录会话或访问令牌，先列出会话并确认对象 |
| `POST /tokens/revoke_all.json` | `sessions_revoke_all` | 退出其他所有会话并撤销其令牌，可能使网页下线 |
| `GET /users/profile/get.json` | `profile_get` | 查询用户资料和偏好 |
| `POST /users/profile/update.json` | `profile_update` | 修改资料、邮箱、交易编辑范围及显示偏好；先查原资料并保留未修改字段；禁止密码参数 |
| `POST /users/avatar/update.json` | `profile_upload_avatar` | 使用本人上传的附件更新头像 |
| `POST /users/avatar/remove.json` | `profile_remove_avatar` | 移除头像 |
| `GET /users/external_auth/list.json` | `external_auth_list` | 查询外部登录绑定 |
| `GET /users/settings/cloud/get.json` | `cloud_settings_get` | 查询已同步的应用设置 |
| `POST /users/settings/cloud/update.json` | `cloud_settings_update` | 更新云端应用设置；默认合并，fullUpdate=true会覆盖全部设置 |
| `POST /users/settings/cloud/disable.json` | `cloud_settings_disable` | 关闭云端设置同步并删除已同步设置 |
| `GET /users/2fa/status.json` | `two_factor_status` | 查询二次认证启用状态；不读取密钥 |
| `GET /data/statistics.json` | `data_statistics` | 查询数据条数与空间统计 |
| `GET /data/export.csv` | `data_export` | 导出流水 CSV；文件可在 Web 助手执行记录下载 |
| `GET /data/export.tsv` | `data_export_tsv` | 导出流水 TSV；文件可在网页执行记录下载 |
| `GET /accounts/list.json` | `accounts_list` | 查询账户、币种及余额 |
| `GET /accounts/get.json` | `accounts_get` | 查询单个账户详情 |
| `POST /accounts/add.json` | `accounts_create` | 创建账户；余额为最小货币单位的整数字符串，明确小数会精确转换，确认时显示正常金额 |
| `POST /accounts/modify.json` | `accounts_modify` | 修改账户；先查询原值 |
| `POST /accounts/update/last_reconciled_time.json` | `accounts_reconcile` | 设置账户对账截止时间 |
| `POST /accounts/hide.json` | `accounts_hide` | 隐藏或显示账户 |
| `POST /accounts/move.json` | `accounts_move` | 调整账户顺序 |
| `POST /accounts/delete.json` | `accounts_delete` | 删除账户 |
| `POST /accounts/sub_account/delete.json` | `accounts_delete_subaccount` | 删除子账户 |
| `GET /transactions/count.json` | `transactions_count` | 统计流水条数 |
| `GET /transactions/list.json` | `transactions_list` | 按条件分页查询流水；金额是最小货币单位整数；type 1余额调整 2收入 3支出 4转账 |
| `GET /transactions/list/by_month.json` | `transactions_month` | 按月分页查询流水 |
| `GET /transactions/list/all.json` | `transactions_all` | 按筛选条件查询全部流水；结果过大时改用分页查询 |
| `GET /transactions/reconciliation_statements.json` | `transactions_reconciliation` | 对账单 |
| `GET /transactions/unreconciled_transaction_counts.json` | `transactions_unreconciled` | 查询未对账流水数量 |
| `GET /transactions/statistics.json` | `transactions_statistics` | 按分类统计；数值由系统计算 |
| `GET /transactions/statistics/trends.json` | `transactions_trends` | 收支趋势 |
| `GET /transactions/statistics/asset_trends.json` | `transactions_asset_trends` | 资产趋势 |
| `GET /transactions/amounts.json` | `transactions_amounts` | 区间金额汇总 |
| `GET /transactions/amounts/daily.json` | `transactions_daily` | 每日金额统计 |
| `GET /transactions/get.json` | `transactions_get` | 查询流水详情 |
| `POST /transactions/add.json` | `transactions_create` | 新增流水；type 2收入 3支出 4转账；金额为最小货币单位整数（CNY 12.34元=1234）；time Unix秒；必须先查账户及二级分类ID |
| `POST /transactions/add_batch.json` | `transactions_create_batch` | 批量新增流水；金额为最小货币单位；须确认每条账户分类与日期 |
| `POST /transactions/modify.json` | `transactions_modify` | 修改流水，先查询并保留未修改字段 |
| `POST /transactions/batch_update/category.json` | `transactions_batch_category` | 批量修改流水分类 |
| `POST /transactions/batch_update/account.json` | `transactions_batch_account` | 批量修改流水账户 |
| `POST /transactions/batch_update/tag/add.json` | `transactions_batch_add_tags` | 批量添加标签 |
| `POST /transactions/batch_update/tag/remove.json` | `transactions_batch_remove_tags` | 批量移除标签 |
| `POST /transactions/batch_update/tag/clear.json` | `transactions_batch_clear_tags` | 批量清空标签 |
| `POST /transactions/move/all.json` | `transactions_move_all` | 将账户的全部流水迁移至另一账户 |
| `POST /transactions/delete.json` | `transactions_delete` | 删除指定流水 |
| `POST /transactions/parse_custom_file.json` | `transactions_parse_custom_file` | 预览自定义导入文件；附件必须由本人在网页 AI 助手上传 |
| `POST /transactions/parse_import.json` | `transactions_parse_import` | 解析导入文件后检查数据，再调用结构化导入动作 |
| `POST /transactions/import.json` | `transactions_import` | 导入已整理的结构化流水；最多100条，返回实际导入数量与完成状态 |
| `GET /transactions/import/process.json` | `transactions_import_process` | 查询导入进度 |
| `POST /transaction/pictures/upload.json` | `pictures_upload` | 上传本人附件作为流水图片，返回pictureId用于新增或修改流水 |
| `POST /transaction/pictures/remove_unused.json` | `pictures_remove_unused` | 删除尚未关联流水的图片 |
| `GET /transaction/categories/list.json` | `categories_list` | 查询收支转账分类；type 1收入 2支出 3转账 |
| `GET /transaction/categories/get.json` | `categories_get` | 查询分类详情 |
| `POST /transaction/categories/add.json` | `categories_create` | 创建分类 |
| `POST /transaction/categories/add_batch.json` | `categories_create_batch` | 批量创建一级及二级分类 |
| `POST /transaction/categories/modify.json` | `categories_modify` | 修改分类 |
| `POST /transaction/categories/hide.json` | `categories_hide` | 隐藏或显示分类 |
| `POST /transaction/categories/move.json` | `categories_move` | 调整分类顺序 |
| `POST /transaction/categories/delete.json` | `categories_delete` | 删除分类 |
| `GET /transaction/tags/groups/list.json` | `tag_groups_list` | 查询标签组 |
| `GET /transaction/tags/groups/get.json` | `tag_groups_get` | 查询标签组详情 |
| `POST /transaction/tags/groups/add.json` | `tag_groups_create` | 创建标签组 |
| `POST /transaction/tags/groups/modify.json` | `tag_groups_modify` | 修改标签组 |
| `POST /transaction/tags/groups/move.json` | `tag_groups_move` | 调整标签组顺序 |
| `POST /transaction/tags/groups/delete.json` | `tag_groups_delete` | 删除标签组 |
| `GET /transaction/tags/list.json` | `tags_list` | 查询标签 |
| `GET /transaction/tags/get.json` | `tags_get` | 查询标签详情 |
| `POST /transaction/tags/add.json` | `tags_create` | 创建标签 |
| `POST /transaction/tags/add_batch.json` | `tags_create_batch` | 批量创建标签 |
| `POST /transaction/tags/modify.json` | `tags_modify` | 修改标签 |
| `POST /transaction/tags/hide.json` | `tags_hide` | 隐藏或显示标签 |
| `POST /transaction/tags/move.json` | `tags_move` | 调整标签顺序 |
| `POST /transaction/tags/delete.json` | `tags_delete` | 删除标签 |
| `GET /transaction/templates/list.json` | `templates_list` | 查询交易模板和计划交易 |
| `GET /transaction/templates/schedules/by_month.json` | `templates_schedules` | 查询某月计划交易 |
| `GET /transaction/templates/get.json` | `templates_get` | 查询模板详情 |
| `POST /transaction/templates/add.json` | `templates_create` | 创建交易模板或计划交易 |
| `POST /transaction/templates/modify.json` | `templates_modify` | 修改交易模板或计划交易 |
| `POST /transaction/templates/hide.json` | `templates_hide` | 隐藏或显示模板 |
| `POST /transaction/templates/move.json` | `templates_move` | 调整模板顺序 |
| `POST /transaction/templates/delete.json` | `templates_delete` | 删除模板或计划交易 |
| `GET /insights/explorers/list.json` | `explorers_list` | 查询自定义分析 |
| `GET /insights/explorers/get.json` | `explorers_get` | 查询分析配置 |
| `POST /insights/explorers/add.json` | `explorers_create` | 创建分析配置 |
| `POST /insights/explorers/modify.json` | `explorers_modify` | 修改分析配置 |
| `POST /insights/explorers/hide.json` | `explorers_hide` | 隐藏或显示分析 |
| `POST /insights/explorers/move.json` | `explorers_move` | 调整分析顺序 |
| `POST /insights/explorers/delete.json` | `explorers_delete` | 删除分析配置 |
| `POST /llm/transactions/recognize_text.json` | `recognize_text` | 调用官方文本记账识别功能，需要服务器启用该功能 |
| `POST /llm/transactions/recognize_receipt_image.json` | `recognize_receipt` | 调用官方票据识别处理本人附件，需要服务器启用图片识别 |
| `POST /llm/code/generate.json` | `generate_chart_code` | 调用官方分析图表代码生成功能；只生成，不执行代码 |
| `GET /custom_icons/list.json` | `custom_icons_list` | 查询已有自定义图标 |
| `POST /custom_icons/upload.json` | `custom_icons_upload` | 使用本人附件创建自定义图标 |
| `POST /custom_icons/move.json` | `custom_icons_move` | 调整已有自定义图标顺序 |
| `POST /custom_icons/delete.json` | `custom_icons_delete` | 删除已有自定义图标 |
| `GET /import_presets/list.json` | `import_presets_list` | 查询导入预设 |
| `GET /import_presets/get.json` | `import_presets_get` | 查询导入预设详情 |
| `POST /import_presets/add.json` | `import_presets_create` | 创建导入预设 |
| `POST /import_presets/modify.json` | `import_presets_modify` | 修改导入预设 |
| `POST /import_presets/move.json` | `import_presets_move` | 调整导入预设顺序 |
| `POST /import_presets/delete.json` | `import_presets_delete` | 删除导入预设 |
| `GET /exchange_rates/latest.json` | `exchange_rates_latest` | 查询汇率 |
| `POST /exchange_rates/user_custom/update.json` | `exchange_rates_update` | 设置自定义汇率 |
| `POST /exchange_rates/user_custom/delete.json` | `exchange_rates_delete` | 删除自定义汇率 |
| `GET /systems/version.json` | `system_version` | 查询系统版本 |

## 网页或客户端处理

这些接口不交给模型，也不让 AI 用多个较小动作绕过密码校验。

| 接口 | 原因 |
| --- | --- |
| `POST /tokens/generate/api.json` | 官方接口要求密码验证 |
| `POST /tokens/generate/mcp.json` | 官方接口要求密码验证 |
| `POST /tokens/refresh.json` | 客户端刷新登录凭据；机器人使用短期凭据，由后端管理 |
| `POST /users/verify_email/resend.json` | 官方接口要求密码验证 |
| `POST /users/external_auth/unlink.json` | 官方接口要求密码验证 |
| `POST /users/external_auth/oauth2/link.json` | 需要用户在外部身份提供商完成登录授权 |
| `POST /users/2fa/enable/request.json` | 涉及认证器密钥、一次性口令和恢复凭据 |
| `POST /users/2fa/enable/confirm.json` | 涉及认证器密钥、一次性口令和恢复凭据 |
| `POST /users/2fa/disable.json` | 官方接口要求密码验证 |
| `POST /users/2fa/recovery/regenerate.json` | 官方接口要求密码验证 |
| `POST /data/clear/all.json` | 官方接口要求密码验证 |
| `POST /data/clear/transactions.json` | 官方接口要求密码验证 |
| `POST /data/clear/transactions/by_account.json` | 官方接口要求密码验证 |
| `POST /transactions/batch_delete.json` | 官方接口要求密码验证 |

登录、注册、找回密码、OAuth 回调、静态文件和地图代理不属于账务 CRUD。AI 自身模型凭据、机器人密钥、管理员名单只由本人在网页或部署配置中维护，不交给模型。
