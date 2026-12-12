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
	"strings"

	"github.com/invopop/jsonschema"
	"github.com/mayswind/ezbookkeeping/pkg/models"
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
	{"accounts_create", "创建账户；余额用金额字符串，须明确币种", "POST", "/accounts/add.json", models.AccountCreateRequest{}, true},
	{"accounts_modify", "修改账户；先查询原值", "POST", "/accounts/modify.json", models.AccountModifyRequest{}, false},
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
	{"transactions_create", "新增流水；type 2收入 3支出 4转账；金额为最小货币单位整数（CNY 12.34元=1234）；time Unix秒；必须先查账户及二级分类ID", "POST", "/transactions/add.json", models.TransactionCreateRequest{}, true},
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
	{"categories_create", "创建分类", "POST", "/transaction/categories/add.json", models.TransactionCategoryCreateRequest{}, true},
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
	{"profile_update", "修改昵称、默认账户、语言、币种和日期数字显示偏好；不允许修改密码、邮箱或身份安全设置", "POST", "/users/profile/update.json", models.UserProfileUpdateRequest{}, false},
	{"data_statistics", "查询数据条数与空间统计", "GET", "/data/statistics.json", struct{}{}, false},
	{"custom_icons_list", "查询已有自定义图标", "GET", "/custom_icons/list.json", struct{}{}, false},
	{"custom_icons_move", "调整已有自定义图标顺序", "POST", "/custom_icons/move.json", models.UserCustomIconMoveRequest{}, false},
	{"custom_icons_delete", "删除已有自定义图标", "POST", "/custom_icons/delete.json", models.UserCustomIconDeleteRequest{}, false},
	{"cloud_settings_get", "查询已同步的应用设置", "GET", "/users/settings/cloud/get.json", struct{}{}, false},
	{"data_export", "导出流水 CSV；文件可在 Web 助手执行记录下载", "GET", "/data/export.csv", models.ExportTransactionDataRequest{}, false},
	{"system_version", "查询系统版本", "GET", "/systems/version.json", struct{}{}, false},
}

func findAction(name string) *action {
	for i := range actions {
		if actions[i].Name == name {
			return &actions[i]
		}
	}
	return nil
}

func (a action) schema() *jsonschema.Schema {
	tag := "json"
	if a.Method == "GET" {
		tag = "form"
	}
	r := jsonschema.Reflector{Anonymous: true, ExpandedStruct: true, RequiredFromJSONSchemaTags: true, FieldNameTag: tag}
	s := r.Reflect(a.Input)
	s.Version = ""
	if a.Name == "profile_update" {
		for _, field := range []string{"password", "oldPassword", "email", "transactionEditScope"} {
			s.Properties.Delete(field)
		}
	}
	t := reflect.TypeOf(a.Input)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if strings.Contains(","+f.Tag.Get("binding")+",", ",required,") {
			s.Required = append(s.Required, strings.Split(f.Tag.Get(tag), ",")[0])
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
	if a.Method == "POST" {
		if _, ok := s.Properties.Get("clientSessionId"); ok {
			fields["clientSessionId"], _ = json.Marshal(operationID)
		}
		encoded, _ := json.Marshal(fields)
		value := reflect.New(reflect.TypeOf(a.Input)).Interface()
		decoder := json.NewDecoder(bytes.NewReader(encoded))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value); err != nil {
			return nil, errors.New("参数类型不符，请检查动作定义")
		}
		return encoded, nil
	}
	return json.Marshal(fields)
}

func (e *Engine) invoke(ctx context.Context, token, timezone string, a *action, args []byte) (string, error) {
	path := "/api/v1" + a.Path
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
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Timezone-Name", timezone)
	req.Header.Set("Accept-Language", "zh-Hans")
	req.Header.Set("User-Agent", "ezBookkeeping AI Assistant")
	recorder := httptest.NewRecorder()
	e.router.ServeHTTP(recorder, req)
	if recorder.Body.Len() > 4<<20 {
		return "", errors.New("结果超过 4 MiB，请缩小查询范围")
	}
	if strings.Contains(recorder.Header().Get("Content-Type"), "csv") && recorder.Code == 200 {
		encoded, _ := json.Marshal(map[string]string{"fileBase64": base64.StdEncoding.EncodeToString(recorder.Body.Bytes()), "fileName": "transactions.csv"})
		return string(encoded), nil
	}
	var result map[string]any
	if json.Unmarshal(recorder.Body.Bytes(), &result) != nil {
		return "", fmt.Errorf("系统接口返回 HTTP %d", recorder.Code)
	}
	if recorder.Code >= 400 || result["success"] == false {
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

func safeToolResult(result string) string {
	var file map[string]any
	if json.Unmarshal([]byte(result), &file) == nil && file["fileBase64"] != nil {
		return `{"success":true,"file":"导出文件已保存，请在 Web 助手执行记录下载"}`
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
