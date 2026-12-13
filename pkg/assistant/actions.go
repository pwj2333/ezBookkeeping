package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
	"github.com/mayswind/ezbookkeeping/pkg/utils"
)

type action struct {
	Name, Summary, Method, Path string
	Input                       any
	Create                      bool
}

// Fixed endpoints only. Model arguments cannot select an HTTP method, URL, UID or token.
var actions = []action{
	{"accounts_list", "查询账户、币种及余额", "GET", "/accounts/list.json", models.AccountListRequest{}, false},
	{"accounts_get", "查询单个账户详情", "GET", "/accounts/get.json", models.AccountGetRequest{}, false},
	{"accounts_create", "创建账户，默认单账户、用户默认币种、系统图标和颜色。category 1现金 2银行 3信用卡 4虚拟 5负债 6应收 7投资 8储蓄 9定期。balance和creditCardLimit是最小货币单位整数字符串，余额自动生成期初流水，balanceTime为Unix秒", "POST", "/accounts/add.json", models.AccountCreateRequest{}, true},
	{"accounts_modify", "修改账户；先查询原值；balance和creditCardLimit为最小货币单位的整数字符串", "POST", "/accounts/modify.json", models.AccountModifyRequest{}, false},
	{"accounts_hide", "隐藏或显示账户", "POST", "/accounts/hide.json", models.AccountHideRequest{}, false},
	{"accounts_reconcile", "设置账户对账截止时间", "POST", "/accounts/update/last_reconciled_time.json", models.AccountUpdateLastReconciledTimeRequest{}, false},
	{"accounts_move", "调整账户顺序", "POST", "/accounts/move.json", models.AccountMoveRequest{}, false},
	{"accounts_delete", "删除账户", "POST", "/accounts/delete.json", models.AccountDeleteRequest{}, false},
	{"accounts_delete_subaccount", "删除子账户", "POST", "/accounts/sub_account/delete.json", models.AccountDeleteRequest{}, false},
	{"transactions_list", "按条件分页查询流水；金额是最小货币单位整数；type 1余额调整 2收入 3支出 4转账", "GET", "/transactions/list.json", models.TransactionListByMaxTimeRequest{}, false},
	{"transactions_get", "查询流水详情", "GET", "/transactions/get.json", models.TransactionGetRequest{}, false},
	{"transactions_count", "统计流水条数", "GET", "/transactions/count.json", models.TransactionCountRequest{}, false},
	{"transactions_statistics", "按分类统计；数值由系统计算", "GET", "/transactions/statistics.json", models.TransactionStatisticRequest{}, false},
	{"transactions_trends", "收支趋势", "GET", "/transactions/statistics/trends.json", models.TransactionStatisticTrendsRequest{}, false},
	{"transactions_asset_trends", "资产趋势", "GET", "/transactions/statistics/asset_trends.json", models.TransactionStatisticAssetTrendsRequest{}, false},
	{"transactions_daily", "每日金额统计", "GET", "/transactions/amounts/daily.json", models.TransactionDailyAmountsRequest{}, false},
	{"transactions_amounts", "区间金额汇总", "GET", "/transactions/amounts.json", models.TransactionAmountsRequest{}, false},
	{"transactions_reconciliation", "对账单", "GET", "/transactions/reconciliation_statements.json", models.TransactionReconciliationStatementRequest{}, false},
	{"transactions_create", "新增流水；type 2收入 3支出 4转账；金额为最小货币单位整数（CNY 12.34元=1234）；time Unix秒；管理员可直接传sourceAccountName、categoryName、destinationAccountName代替ID，系统按需建账", "POST", "/transactions/add.json", models.TransactionCreateRequest{}, true},
	{"transactions_modify", "修改流水，先查询并保留未修改字段", "POST", "/transactions/modify.json", models.TransactionModifyRequest{}, false},
	{"transactions_create_batch", "批量新增流水；金额为最小货币单位；须确认每条账户分类与日期", "POST", "/transactions/add_batch.json", models.TransactionCreateBatchRequest{}, false},
	{"transactions_import", "导入已整理的结构化流水；最多100条，返回实际导入数量与完成状态", "POST", "/transactions/import.json", models.TransactionImportRequest{}, false},
	{"transactions_delete", "删除指定流水", "POST", "/transactions/delete.json", models.TransactionDeleteRequest{}, false},
	{"transactions_batch_category", "批量修改流水分类", "POST", "/transactions/batch_update/category.json", models.TransactionBatchUpdateCategoryRequest{}, false},
	{"transactions_batch_account", "批量修改流水账户", "POST", "/transactions/batch_update/account.json", models.TransactionBatchUpdateAccountRequest{}, false},
	{"transactions_batch_add_tags", "批量添加标签", "POST", "/transactions/batch_update/tag/add.json", models.TransactionBatchAddTagsRequest{}, false},
	{"transactions_batch_remove_tags", "批量移除标签", "POST", "/transactions/batch_update/tag/remove.json", models.TransactionBatchRemoveTagsRequest{}, false},
	{"transactions_batch_clear_tags", "批量清空标签", "POST", "/transactions/batch_update/tag/clear.json", models.TransactionBatchClearTagsRequest{}, false},
	{"transactions_move_all", "将账户的全部流水迁移至另一账户", "POST", "/transactions/move/all.json", models.TransactionMoveBetweenAccountsRequest{}, false},
	{"categories_list", "查询收支转账分类；type 1收入 2支出 3转账", "GET", "/transaction/categories/list.json", models.TransactionCategoryListRequest{}, false},
	{"categories_get", "查询分类详情", "GET", "/transaction/categories/get.json", models.TransactionCategoryGetRequest{}, false},
	{"categories_create", "创建分类，type 1收入 2支出 3转账；先建一级分类，再以其ID作为parentId建二级分类，图标颜色可省略", "POST", "/transaction/categories/add.json", models.TransactionCategoryCreateRequest{}, true},
	{"categories_create_batch", "批量创建一级及二级分类", "POST", "/transaction/categories/add_batch.json", models.TransactionCategoryCreateBatchRequest{}, false},
	{"categories_modify", "修改分类", "POST", "/transaction/categories/modify.json", models.TransactionCategoryModifyRequest{}, false},
	{"categories_hide", "隐藏或显示分类", "POST", "/transaction/categories/hide.json", models.TransactionCategoryHideRequest{}, false},
	{"categories_move", "调整分类顺序", "POST", "/transaction/categories/move.json", models.TransactionCategoryMoveRequest{}, false},
	{"categories_delete", "删除分类", "POST", "/transaction/categories/delete.json", models.TransactionCategoryDeleteRequest{}, false},
	{"tags_list", "查询标签", "GET", "/transaction/tags/list.json", struct{}{}, false},
	{"tags_get", "查询标签详情", "GET", "/transaction/tags/get.json", models.TransactionTagGetRequest{}, false},
	{"tags_create", "创建标签", "POST", "/transaction/tags/add.json", models.TransactionTagCreateRequest{}, true},
	{"tags_create_batch", "批量创建标签", "POST", "/transaction/tags/add_batch.json", models.TransactionTagCreateBatchRequest{}, false},
	{"tags_modify", "修改标签", "POST", "/transaction/tags/modify.json", models.TransactionTagModifyRequest{}, false},
	{"tags_hide", "隐藏或显示标签", "POST", "/transaction/tags/hide.json", models.TransactionTagHideRequest{}, false},
	{"tags_move", "调整标签顺序", "POST", "/transaction/tags/move.json", models.TransactionTagMoveRequest{}, false},
	{"tags_delete", "删除标签", "POST", "/transaction/tags/delete.json", models.TransactionTagDeleteRequest{}, false},
	{"tag_groups_list", "查询标签组", "GET", "/transaction/tags/groups/list.json", struct{}{}, false},
	{"tag_groups_get", "查询标签组详情", "GET", "/transaction/tags/groups/get.json", models.TransactionTagGroupGetRequest{}, false},
	{"tag_groups_create", "创建标签组", "POST", "/transaction/tags/groups/add.json", models.TransactionTagGroupCreateRequest{}, true},
	{"tag_groups_modify", "修改标签组", "POST", "/transaction/tags/groups/modify.json", models.TransactionTagGroupModifyRequest{}, false},
	{"tag_groups_move", "调整标签组顺序", "POST", "/transaction/tags/groups/move.json", models.TransactionTagGroupMoveRequest{}, false},
	{"tag_groups_delete", "删除标签组", "POST", "/transaction/tags/groups/delete.json", models.TransactionTagGroupDeleteRequest{}, false},
	{"templates_list", "查询交易模板和计划交易", "GET", "/transaction/templates/list.json", models.TransactionTemplateListRequest{}, false},
	{"templates_get", "查询模板详情", "GET", "/transaction/templates/get.json", models.TransactionTemplateGetRequest{}, false},
	{"templates_schedules", "查询某月计划交易", "GET", "/transaction/templates/schedules/by_month.json", models.ScheduledTransactionMonthRequest{}, false},
	{"templates_create", "创建交易模板或计划交易", "POST", "/transaction/templates/add.json", models.TransactionTemplateCreateRequest{}, true},
	{"templates_modify", "修改交易模板或计划交易", "POST", "/transaction/templates/modify.json", models.TransactionTemplateModifyRequest{}, false},
	{"templates_hide", "隐藏或显示模板", "POST", "/transaction/templates/hide.json", models.TransactionTemplateHideRequest{}, false},
	{"templates_move", "调整模板顺序", "POST", "/transaction/templates/move.json", models.TransactionTemplateMoveRequest{}, false},
	{"templates_delete", "删除模板或计划交易", "POST", "/transaction/templates/delete.json", models.TransactionTemplateDeleteRequest{}, false},
	{"explorers_list", "查询自定义分析", "GET", "/insights/explorers/list.json", struct{}{}, false},
	{"explorers_get", "查询分析配置", "GET", "/insights/explorers/get.json", models.InsightsExplorerGetRequest{}, false},
	{"explorers_create", "创建分析配置", "POST", "/insights/explorers/add.json", models.InsightsExplorerCreateRequest{}, true},
	{"explorers_modify", "修改分析配置", "POST", "/insights/explorers/modify.json", models.InsightsExplorerModifyRequest{}, false},
	{"explorers_hide", "隐藏或显示分析", "POST", "/insights/explorers/hide.json", models.InsightsExplorerHideRequest{}, false},
	{"explorers_move", "调整分析顺序", "POST", "/insights/explorers/move.json", models.InsightsExplorerMoveRequest{}, false},
	{"explorers_delete", "删除分析配置", "POST", "/insights/explorers/delete.json", models.InsightsExplorerDeleteRequest{}, false},
	{"import_presets_list", "查询导入预设", "GET", "/import_presets/list.json", struct{}{}, false},
	{"import_presets_get", "查询导入预设详情", "GET", "/import_presets/get.json", models.ImportPresetGetRequest{}, false},
	{"import_presets_create", "创建导入预设", "POST", "/import_presets/add.json", models.ImportPresetCreateRequest{}, true},
	{"import_presets_modify", "修改导入预设", "POST", "/import_presets/modify.json", models.ImportPresetModifyRequest{}, false},
	{"import_presets_move", "调整导入预设顺序", "POST", "/import_presets/move.json", models.ImportPresetMoveRequest{}, false},
	{"import_presets_delete", "删除导入预设", "POST", "/import_presets/delete.json", models.ImportPresetDeleteRequest{}, false},
	{"exchange_rates_latest", "查询汇率", "GET", "/exchange_rates/latest.json", struct{}{}, false},
	{"exchange_rates_update", "设置自定义汇率", "POST", "/exchange_rates/user_custom/update.json", models.UserCustomExchangeRateUpdateRequest{}, false},
	{"exchange_rates_delete", "删除自定义汇率", "POST", "/exchange_rates/user_custom/delete.json", models.UserCustomExchangeRateDeleteRequest{}, false},
	{"profile_get", "查询用户资料和偏好", "GET", "/users/profile/get.json", struct{}{}, false},
	{"profile_update", "修改资料、邮箱、交易编辑范围及显示偏好；先查原资料并保留未修改字段；禁止密码参数", "POST", "/users/profile/update.json", models.UserProfileUpdateRequest{}, false},
	{"data_statistics", "查询数据条数与空间统计", "GET", "/data/statistics.json", struct{}{}, false},
	{"custom_icons_list", "查询已有自定义图标", "GET", "/custom_icons/list.json", struct{}{}, false},
	{"custom_icons_move", "调整已有自定义图标顺序", "POST", "/custom_icons/move.json", models.UserCustomIconMoveRequest{}, false},
	{"custom_icons_delete", "删除已有自定义图标", "POST", "/custom_icons/delete.json", models.UserCustomIconDeleteRequest{}, false},
	{"cloud_settings_get", "查询已同步的应用设置", "GET", "/users/settings/cloud/get.json", struct{}{}, false},
	{"data_export", "导出流水 CSV；文件可在 Web 助手执行记录下载", "GET", "/data/export.csv", models.ExportTransactionDataRequest{}, false},
	{"system_version", "查询系统版本", "GET", "/systems/version.json", struct{}{}, false},
	{"sessions_list", "查询登录会话及访问令牌记录；tokenId仅为撤销记录ID，不是访问凭据", "GET", "/tokens/list.json", struct{}{}, false},
	{"sessions_revoke", "撤销指定登录会话或访问令牌，先列出会话并确认对象", "POST", "/tokens/revoke.json", models.TokenRevokeRequest{}, false},
	{"sessions_revoke_all", "退出其他所有会话并撤销其令牌，可能使网页下线", "POST", "/tokens/revoke_all.json", struct{}{}, false},
	{"profile_remove_avatar", "移除头像", "POST", "/users/avatar/remove.json", struct{}{}, false},
	{"external_auth_list", "查询外部登录绑定", "GET", "/users/external_auth/list.json", struct{}{}, false},
	{"cloud_settings_update", "更新云端应用设置；默认合并，fullUpdate=true会覆盖全部设置", "POST", "/users/settings/cloud/update.json", models.UserApplicationCloudSettingsUpdateRequest{}, false},
	{"cloud_settings_disable", "关闭云端设置同步并删除已同步设置", "POST", "/users/settings/cloud/disable.json", struct{}{}, false},
	{"two_factor_status", "查询二次认证启用状态；不读取密钥", "GET", "/users/2fa/status.json", struct{}{}, false},
	{"data_export_tsv", "导出流水 TSV；文件可在网页执行记录下载", "GET", "/data/export.tsv", models.ExportTransactionDataRequest{}, false},
	{"transactions_month", "按月分页查询流水", "GET", "/transactions/list/by_month.json", models.TransactionListInMonthByPageRequest{}, false},
	{"transactions_all", "按筛选条件查询全部流水；结果过大时改用分页查询", "GET", "/transactions/list/all.json", models.TransactionAllListRequest{}, false},
	{"transactions_unreconciled", "查询未对账流水数量", "GET", "/transactions/unreconciled_transaction_counts.json", models.TransactionUnreconciledCountRequest{}, false},
	{"transactions_import_process", "查询导入进度", "GET", "/transactions/import/process.json", models.TransactionImportProcessRequest{}, false},
	{"pictures_remove_unused", "删除尚未关联流水的图片", "POST", "/transaction/pictures/remove_unused.json", models.TransactionPictureUnusedDeleteRequest{}, false},
	{"recognize_text", "调用官方文本记账识别功能，需要服务器启用该功能", "POST", "/llm/transactions/recognize_text.json", models.TransactionTextRecognitionRequest{}, false},
	{"generate_chart_code", "调用官方分析图表代码生成功能；只生成，不执行代码", "POST", "/llm/code/generate.json", models.CodingAssistantRequest{}, false},
	{"profile_upload_avatar", "使用本人上传的附件更新头像", "POST", "/users/avatar/update.json", attachmentRequest{}, false},
	{"transactions_parse_custom_file", "预览自定义导入文件；附件必须由本人在网页 AI 助手上传", "POST", "/transactions/parse_custom_file.json", importAttachmentRequest{}, false},
	{"transactions_parse_import", "解析导入文件后检查数据，再调用结构化导入动作", "POST", "/transactions/parse_import.json", importAttachmentRequest{}, false},
	{"pictures_upload", "上传本人附件作为流水图片，返回pictureId用于新增或修改流水", "POST", "/transaction/pictures/upload.json", attachmentRequest{}, false},
	{"recognize_receipt", "调用官方票据识别处理本人附件，需要服务器启用图片识别", "POST", "/llm/transactions/recognize_receipt_image.json", attachmentRequest{}, false},
	{"custom_icons_upload", "使用本人附件创建自定义图标", "POST", "/custom_icons/upload.json", attachmentRequest{}, false},
}

func findAction(name string) *action {
	for i := range actions {
		if actions[i].Name == name {
			return &actions[i]
		}
	}
	return nil
}

func (e *Engine) availableActions() map[string]*action {
	routes := make(map[string]bool)
	for _, r := range e.router.Routes() {
		routes[r.Method+r.Path] = true
	}
	result := make(map[string]*action)
	for i := range actions {
		a := &actions[i]
		if routes[a.Method+"/api/v1"+a.Path] {
			result[a.Name] = a
		}
	}
	return result
}

func (a action) schema() *jsonschema.Schema {
	tag := "json"
	if a.Method == "GET" {
		tag = "form"
	}
	r := jsonschema.Reflector{Anonymous: true, ExpandedStruct: true, RequiredFromJSONSchemaTags: true, FieldNameTag: tag}
	s := r.Reflect(a.Input)
	s.Version = ""
	if a.Name == "accounts_create" || a.Name == "accounts_modify" {
		for _, key := range []string{"balance", "creditCardLimit"} {
			if field, found := s.Properties.Get(key); found {
				field.Description = "最小货币单位的整数字符串，例如人民币141030.59元传\"14103059\"；禁止使用浮点运算。"
			}
		}
	}
	if a.Name == "profile_update" {
		for _, field := range []string{"password", "oldPassword"} {
			s.Properties.Delete(field)
		}
	}
	if a.Name == "cloud_settings_update" {
		s.Description = "settingValue 使用字符串表示值，可用设置及类型：" + jsonString(models.ALL_ALLOWED_CLOUD_SYNC_APP_SETTING_KEY_TYPES)
	}
	t := reflect.TypeOf(a.Input)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if strings.Contains(","+f.Tag.Get("binding")+",", ",required,") {
			key := strings.Split(f.Tag.Get(tag), ",")[0]
			if (a.Name == "accounts_create" && (key == "icon" || key == "color" || key == "type" || key == "currency")) || (a.Name == "categories_create" && key == "color") {
				continue
			}
			s.Required = append(s.Required, key)
		}
	}
	return s
}

func normalizeArguments(a *action, raw json.RawMessage, operationID string) ([]byte, error) {
	if len(raw) > 64<<10 {
		return nil, errors.New("动作参数过大")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, errors.New("动作参数须为 JSON 对象")
	}
	s := a.schema()
	if a.Name == "transactions_list" && fields["count"] == nil {
		fields["count"] = json.RawMessage("20")
	}
	if a.Name == "transactions_list" || a.Name == "transactions_count" {
		for _, key := range []string{"min_time", "max_time"} {
			value, _ := strconv.ParseInt(scalar(fields[key]), 10, 64)
			if value >= 100000000 && value < 10000000000 {
				if key == "min_time" {
					value = utils.GetMinTransactionTimeFromUnixTime(value)
				} else {
					value = utils.GetMaxTransactionTimeFromUnixTime(value)
				}
				fields[key] = rawValue(value)
			}
		}
	}
	if a.Name == "transactions_create" && (fields["sourceAmount"] == nil || scalar(fields["sourceAmount"]) == "") {
		return nil, errors.New("请核对交易金额")
	}
	if a.Method == "POST" {
		if err := normalizeFields(fields, reflect.TypeOf(a.Input), 0); err != nil {
			return nil, err
		}
	}
	for key := range fields {
		if _, ok := s.Properties.Get(key); !ok {
			return nil, fmt.Errorf("未知参数 %s", key)
		}
		if strings.HasPrefix(strings.TrimSpace(string(fields[key])), "[") {
			var items []json.RawMessage
			if json.Unmarshal(fields[key], &items) != nil || len(items) > 100 {
				return nil, errors.New("单次批量操作最多100项")
			}
		}
	}
	for _, key := range s.Required {
		if key == "clientSessionId" {
			continue
		}
		value, present := fields[key]
		if !present || string(value) == "null" || string(value) == `""` {
			return nil, fmt.Errorf("缺少必填信息 %s：先查询已有资料；不能确定时只向用户询问该业务信息", key)
		}
	}
	if a.Method == "POST" {
		if _, ok := s.Properties.Get("clientSessionId"); ok {
			fields["clientSessionId"], _ = json.Marshal(operationID)
		}
		encoded, _ := json.Marshal(fields)
		value := reflect.New(reflect.TypeOf(a.Input)).Interface()
		decoder := json.NewDecoder(bytes.NewReader(encoded))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value); err != nil {
			return nil, fmt.Errorf("核对字段类型后修正，保留原始金额和对象：%w", err)
		}
		return encoded, nil
	}
	return json.Marshal(fields)
}

func rawValue(value any) json.RawMessage { return json.RawMessage(jsonString(value)) }

func scalar(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func normalizeFields(fields map[string]json.RawMessage, t reflect.Type, depth int) error {
	if depth > 5 || fields == nil {
		return errors.New("请检查嵌套的子项")
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		raw := fields[key]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Pointer && ft.Elem().Elem().Kind() == reflect.Struct {
			var rows []map[string]json.RawMessage
			if json.Unmarshal(raw, &rows) != nil || len(rows) > 100 {
				return fmt.Errorf("%s 应为不超过100项的对象数组", key)
			}
			for _, row := range rows {
				if err := normalizeFields(row, ft.Elem().Elem(), depth+1); err != nil {
					return err
				}
			}
			fields[key] = rawValue(rows)
		} else if _, err := strconv.ParseInt(scalar(raw), 10, 64); err == nil {
			if strings.Contains(options, "string") {
				fields[key] = rawValue(scalar(raw))
			} else if (ft.Kind() >= reflect.Int && ft.Kind() <= reflect.Int64) || (ft.Kind() >= reflect.Uint && ft.Kind() <= reflect.Uint64) {
				n, _ := strconv.ParseInt(scalar(raw), 10, 64)
				fields[key] = rawValue(n)
			}
		}
	}
	switch t.Name() {
	case "AccountCreateRequest", "TransactionCategoryCreateRequest", "TransactionCategoryCreateWithSubCategories":
		defaultIcon := "1"
		if t.Name() == "AccountCreateRequest" {
			if fields["type"] == nil {
				fields["type"] = rawValue(1)
			}
			if category, _ := strconv.Atoi(scalar(fields["category"])); category >= 1 && category <= 9 {
				defaultIcon = []string{"1", "100", "100", "500", "600", "700", "800", "100", "110"}[category-1]
			}
		}
		if icon, _ := strconv.ParseInt(scalar(fields["icon"]), 10, 64); icon <= 0 && scalar(fields["iconType"]) != "1" {
			fields["icon"] = rawValue(defaultIcon)
		}
		if scalar(fields["color"]) == "" {
			fields["color"] = rawValue("000000")
		}
	}
	if color := scalar(fields["color"]); strings.HasPrefix(color, "#") {
		fields["color"] = rawValue(color[1:])
	}
	for _, key := range []string{"balance", "creditCardLimit", "sourceAmount", "destinationAmount"} {
		value := scalar(fields[key])
		if value == "" {
			continue
		}
		// Decimal notation is unambiguously major units; integer strings already follow the official API.
		amount, err := utils.StringToInt64(value)
		if strings.Contains(value, ".") && len(value) <= 18 {
			amount, err = utils.ParseAmount(value)
		}
		if err != nil || amount < models.MinimumTransactionAmount || amount > models.MaximumTransactionAmount {
			return errors.New("金额格式无效，请使用范围内且最多两位小数的金额")
		}
		if key == "balance" || key == "creditCardLimit" {
			fields[key] = rawValue(utils.Int64ToString(amount))
			if key == "creditCardLimit" && amount == 0 {
				delete(fields, key)
			}
			if key == "balance" && amount != 0 && t.Name() == "AccountCreateRequest" && scalar(fields["balanceTime"]) == "" {
				fields["balanceTime"] = rawValue(time.Now().Unix())
			}
		} else {
			fields[key] = rawValue(amount)
		}
	}
	return nil
}

func (e *Engine) invoke(ctx context.Context, token, timezone string, a *action, args []byte) (string, error) {
	path := "/api/v1" + a.Path
	contentType := "application/json"
	if field := attachmentField(a.Name); field != "" {
		claims, _, err := services.Tokens.ParseToken(core.NewNullContext(), token, core.NormalTokenScopeAll)
		if err != nil {
			return "", err
		}
		var errBody error
		args, contentType, errBody = e.attachmentBody(claims.Uid, field, args)
		if errBody != nil {
			return "", errBody
		}
	}
	if a.Method == "GET" {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(args, &values); err != nil {
			return "", err
		}
		query := url.Values{}
		for key, raw := range values {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				value = string(raw)
			}
			query.Set(key, value)
		}
		path += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, a.Method, path, bytes.NewReader(args))
	if err != nil {
		return "", err
	}
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Timezone-Name", timezone)
	req.Header.Set("Accept-Language", "zh-Hans")
	req.Header.Set("User-Agent", "ezBookkeeping AI Assistant")
	recorder := httptest.NewRecorder()
	e.router.ServeHTTP(recorder, req)
	if recorder.Body.Len() > 4<<20 {
		return "", errors.New("结果超过 4 MiB，请缩小查询范围")
	}
	if (a.Name == "data_export" || a.Name == "data_export_tsv") && recorder.Code == 200 && !strings.Contains(recorder.Header().Get("Content-Type"), "json") {
		filename := "transactions.csv"
		if a.Name == "data_export_tsv" {
			filename = "transactions.tsv"
		}
		encoded, _ := json.Marshal(map[string]string{"fileBase64": base64.StdEncoding.EncodeToString(recorder.Body.Bytes()), "fileName": filename})
		return string(encoded), nil
	}
	var result map[string]any
	if !decodeExact(recorder.Body.Bytes(), &result) || result["success"] == nil {
		return "", fmt.Errorf("系统接口返回 HTTP %d", recorder.Code)
	}
	if recorder.Code >= 400 || result["success"] != true {
		return recorder.Body.String(), errors.New("系统拒绝该操作，请查看执行记录")
	}
	redactTokens(result)
	return jsonString(result), nil
}

func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("模型地址无法解析")
	}
	for _, ip := range ips {
		if privateIP(ip.IP) {
			return nil, errors.New("模型地址解析为私有或保留地址，请在控制台显式允许")
		}
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

func jsonString(value any) string { encoded, _ := json.Marshal(value); return string(encoded) }

func decodeExact(data []byte, target any) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return json.Valid(data) && decoder.Decode(target) == nil
}

func safeToolResult(result string) string {
	var file map[string]any
	if decodeExact([]byte(result), &file) && file["fileBase64"] != nil {
		return `{"success":true,"file":"已生成文件，机器人私聊将尝试发送，网页执行记录也可下载"}`
	}
	if file != nil {
		redactTokens(file)
		result = jsonString(file)
	}
	if len(result) > 24000 {
		return "{\"error\":\"结果过长，请缩小查询范围\"}"
	}
	return result
}
