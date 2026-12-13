package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
	"github.com/mayswind/ezbookkeeping/pkg/utils"
)

func namedSchema(s *jsonschema.Schema) {
	for _, name := range []string{"sourceAccountName", "destinationAccountName", "categoryName", "currency", "destinationCurrency"} {
		s.Properties.Set(name, &jsonschema.Schema{Type: "string"})
	}
	s.Required = []string{"type", "sourceAmount"}
	s.Description = "使用账户名及分类名，或全部使用已查到的编号。缺省时间用消息时间，缺省币种按账户及用户偏好。"
}

func (e *Engine) namedTransaction(ctx context.Context, task *models.AssistantTask, token string, raw json.RawMessage, messages []message) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 64<<10 || json.Unmarshal(raw, &fields) != nil || fields["sourceAccountName"] == nil {
		return raw, nil
	}
	row := billRow{Account: scalar(fields["sourceAccountName"]), Category: scalar(fields["categoryName"]), To: scalar(fields["destinationAccountName"]), Currency: scalar(fields["currency"]), ToCurrency: scalar(fields["destinationCurrency"])}
	for _, name := range []string{"sourceAccountName", "destinationAccountName", "categoryName", "currency", "destinationCurrency"} {
		delete(fields, name)
	}
	for _, key := range []string{"sourceAccountId", "destinationAccountId", "categoryId"} {
		if id := scalar(fields[key]); id != "" && id != "0" {
			return nil, errors.New("对象名和编号不能混用，请先查询并核对")
		}
	}
	// Validate the entire proposed row before creating any missing references.
	fields["sourceAccountId"] = rawValue("1")
	body, err := e.prepare(ctx, task, token, findAction("transactions_create"), rawValue(fields), &models.AssistantOperation{})
	if err != nil {
		return nil, err
	}
	var req models.TransactionCreateRequest
	if json.Unmarshal(body, &req) != nil || req.Type < 2 || req.Type > 4 || req.Time <= 0 {
		return nil, errors.New("请核对交易类型和日期")
	}
	row.Date = time.Unix(req.Time, 0).In(time.FixedZone("", int(req.UtcOffset)*60)).Format(time.DateTime)
	row.Offset = &req.UtcOffset
	row.Type, row.Amount, row.Comment = req.Type, utils.FormatAmount(req.SourceAmount), req.Comment
	if fields["destinationAmount"] != nil {
		row.Received = utils.FormatAmount(req.DestinationAmount)
	}
	d := importDraft{Rows: []billRow{row}}
	p, preview, err := planBill(task, &d, 0)
	if err != nil {
		return nil, errors.New("请先查账户和分类再使用编号")
	}
	if p == nil {
		_, problem, _ := strings.Cut(preview, "第 1 行，")
		return nil, errors.New(strings.TrimSuffix(problem, " 补充后会重新预览。"))
	}
	if len(p.Items) == 0 {
		return nil, errors.New("已有相同时间、金额和账户的流水，先询问是否是另外一笔")
	}
	input := task.Input
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			if messages[i].Content == task.Input {
				break
			}
			input += "\n" + messages[i].Content
		}
	}
	for name := range p.NewAccounts {
		if !strings.Contains(input, name) {
			return nil, errors.New("用户未明确提及新账户名，请先询问")
		}
	}
	for key := range p.NewCategories {
		if !strings.Contains(input, key[2:]) {
			return nil, errors.New("用户未明确提及新分类名，请先询问")
		}
	}
	if err = e.resolveBill(ctx, task, token, &d, p); err != nil {
		return nil, err
	}
	entry := p.Items[0]
	req.SourceAccountId, req.CategoryId, req.DestinationAccountId, req.DestinationAmount = entry.SourceAccountId, entry.CategoryId, entry.DestinationAccountId, entry.DestinationAmount
	return rawValue(req), nil
}

// Read the current object before filling omitted fields. The same snapshot must
// still be current immediately before the handler runs.
func (e *Engine) prepare(ctx context.Context, task *models.AssistantTask, token string, a *action, raw json.RawMessage, op *models.AssistantOperation) ([]byte, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 64<<10 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("需要一个完整的参数对象")
	}
	if a.Name == "accounts_create" {
		if scalar(fields["currency"]) == "" {
			user, err := services.Users.GetUserById(core.NewNullContext(), task.Uid)
			if err != nil || user.DefaultCurrency == "" {
				return nil, errors.New("请询问使用什么币种")
			}
			fields["currency"] = rawValue(user.DefaultCurrency)
		}
		if scalar(fields["balanceTime"]) == "" || scalar(fields["balanceTime"]) == "0" {
			if balance := scalar(fields["balance"]); balance != "" && balance != "0" {
				fields["balanceTime"] = rawValue(task.Created / 1000)
			}
		}
	}
	if a.Name == "transactions_create" {
		if fields["sourceAmount"] == nil {
			return nil, errors.New("请先确定金额")
		}
		if fields["time"] == nil {
			fields["time"] = rawValue(task.Created / 1000)
		}
		if fields["utcOffset"] == nil {
			when, _ := utils.StringToInt64(scalar(fields["time"]))
			if zone, err := time.LoadLocation(task.Timezone); err == nil {
				_, offset := time.Unix(when, 0).In(zone).Zone()
				fields["utcOffset"] = rawValue(offset / 60)
			}
		}
	}
	if strings.HasSuffix(a.Name, "_modify") && fields["id"] != nil {
		getter := findAction(strings.TrimSuffix(a.Name, "_modify") + "_get")
		if getter != nil {
			result, err := e.target(ctx, token, task.Timezone, getter, fields["id"])
			if err != nil {
				return nil, err
			}
			op.Snapshot = hash(result)
			var current struct {
				Result map[string]json.RawMessage `json:"result"`
			}
			if json.Unmarshal([]byte(result), &current) != nil || current.Result == nil {
				return nil, errors.New("请先查询要修改的对象")
			}
			old := current.Result
			if a.Name == "accounts_modify" {
				if fields["balance"] != nil && scalar(fields["balance"]) != scalar(old["balance"]) {
					return nil, errors.New("已有账户不能直接改余额，请先查余额和流水，核对调整方式")
				}
				delete(fields, "balance")
				delete(old, "balance")
				if old["subAccounts"] != nil {
					var children, edits []map[string]json.RawMessage
					if json.Unmarshal(old["subAccounts"], &children) != nil || (fields["subAccounts"] != nil && json.Unmarshal(fields["subAccounts"], &edits) != nil) {
						return nil, errors.New("请核对子账户")
					}
					for _, child := range children {
						for key := range child {
							if _, ok := a.schema().Properties.Get(key); !ok || key == "balance" {
								delete(child, key)
							}
						}
						for _, edit := range edits {
							if scalar(edit["id"]) == scalar(child["id"]) {
								for k, v := range edit {
									child[k] = v
								}
							}
						}
					}
					for _, edit := range edits {
						if scalar(edit["id"]) == "" || scalar(edit["id"]) == "0" {
							children = append(children, edit)
						}
					}
					fields["subAccounts"] = rawValue(children)
				}
			}
			if a.Name == "transactions_modify" && fields["pictureIds"] == nil {
				var pictures []models.TransactionPictureInfoBasicResponse
				if json.Unmarshal(old["pictures"], &pictures) == nil {
					var ids []string
					for _, p := range pictures {
						ids = append(ids, utils.Int64ToString(p.PictureId))
					}
					fields["pictureIds"] = rawValue(ids)
				}
			}
			schema := a.schema()
			for key, value := range old {
				if _, ok := schema.Properties.Get(key); ok && fields[key] == nil {
					fields[key] = value
				}
			}
		}
	}
	return normalizeArguments(a, rawValue(fields), op.Id)
}

func (e *Engine) target(ctx context.Context, token, zone string, getter *action, id json.RawMessage) (string, error) {
	args := map[string]any{"id": id}
	if getter.Name == "transactions_get" {
		args["with_pictures"] = true
	}
	return e.invoke(ctx, token, zone, getter, rawValue(args))
}

// Confirmed file batches and explicit continuations share the normal write log.
// An interrupted write is never retried just because its receipt is missing.
func (e *Engine) writeOnce(ctx context.Context, task *models.AssistantTask, token, name, key string, args any) (string, error) {
	a := e.availableActions()[name]
	if a == nil {
		return "", errors.New("当前账本暂不能执行此操作")
	}
	count, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND status IN (?,?)", task.Id, "running", "uncertain").Count(new(models.AssistantOperation))
	if err != nil || count > 0 {
		return "", errors.New("先核对上次结果")
	}
	op := models.AssistantOperation{Id: hash(task.Id + ":" + name + ":" + key)[:32], TaskId: task.Id, Uid: task.Uid, Name: name, Status: "approved", Expires: time.Now().Add(10 * time.Minute).Unix(), Created: time.Now().UnixMilli()}
	var previous models.AssistantOperation
	found, err := e.db().NewSession(core.NewNullContext()).ID(op.Id).Get(&previous)
	if err != nil {
		return "", err
	}
	if found {
		if previous.Status == "complete" {
			return previous.Result, nil
		}
		return previous.Result, errors.New("需核对上次结果")
	}
	body, err := normalizeArguments(a, rawValue(args), op.Id)
	if err != nil {
		return "", err
	}
	op.Arguments = string(body)
	if _, err = e.db().NewSession(core.NewNullContext()).Insert(&op); err != nil {
		return "", err
	}
	return e.execute(ctx, task, token, &op)
}

var amountText = regexp.MustCompile(`[+-]?[0-9]+(?:\.[0-9]+)?`)

// Only an explicit continuation can recover a pre-upgrade validation failure.
// Stop at the newest business write, including a successful or uncertain one.
func (e *Engine) resumeAccount(ctx context.Context, task *models.AssistantTask, token string, history []models.AssistantTask) bool {
	switch strings.Trim(task.Input, " 。！!") {
	case "继续刚才那笔", "继续上一笔", "继续刚才那一笔", "继续刚才的操作":
	default:
		return false
	}
	for _, old := range history {
		if old.FollowTaskId != "" || old.Actor != task.Actor {
			continue
		}
		if old.ResumeFrom != "" || old.Status == "cancelled" || old.Status == "uncertain" || old.ImportDraft != "" {
			break
		}
		var messages []message
		if json.Unmarshal([]byte(old.Messages), &messages) != nil {
			continue
		}
		for j := len(messages) - 2; j >= 0; j-- {
			if len(messages[j].ToolCalls) != 1 {
				continue
			}
			call := messages[j].ToolCalls[0]
			var req struct {
				Name      string
				Arguments map[string]json.RawMessage
			}
			if call.Function.Name != "execute_action" || json.Unmarshal([]byte(call.Function.Arguments), &req) != nil {
				continue
			}
			a := findAction(req.Name)
			if a == nil || a.Method == "GET" {
				continue
			}
			result := messages[j+1]
			if req.Name != "accounts_create" || result.Role != "tool" || result.ToolCallID != call.ID || (!validationFailure(result.Content) && !strings.Contains(result.Content, "参数类型不符")) {
				return false
			}
			var ops []models.AssistantOperation
			if e.db().NewSession(core.NewNullContext()).Where("task_id = ?", old.Id).Find(&ops) != nil {
				return false
			}
			for _, op := range ops {
				if action := findAction(op.Name); action != nil && action.Method != "GET" && !(op.Status == "failed" && validationFailure(op.Result)) {
					return false
				}
			}
			args := req.Arguments
			name := scalar(args["name"])
			if name == "" || scalar(args["type"]) != "1" || args["subAccounts"] != nil || scalar(args["currency"]) == "" {
				return false
			}
			mentioned := strings.Contains(old.Input, name)
			for _, entry := range history {
				if entry.Actor == task.Actor && entry.Created <= old.Created && old.Created-entry.Created < 24*60*60*1000 && strings.Contains(entry.Input, name) {
					mentioned = true
				}
			}
			if !mentioned {
				return false
			}
			balance, err := utils.StringToInt64(scalar(args["balance"]))
			matched := false
			for _, text := range amountText.FindAllString(strings.ReplaceAll(old.Input, ",", ""), -1) {
				if n, err := utils.ParseAmount(text); err == nil && balance == n {
					matched = true
				}
			}
			if err != nil || !matched {
				return false
			}
			accounts, err := services.Accounts.GetAllAccountsByUid(core.NewNullContext(), task.Uid)
			if err != nil {
				return false
			}
			for _, account := range accounts {
				if strings.EqualFold(strings.TrimSpace(account.Name), strings.TrimSpace(name)) {
					_ = e.saveTask(task, "complete", "已经有名为“"+name+"”的账户，没有重复建账，也没有修改余额。", nil)
					return true
				}
			}
			task.ResumeFrom = old.Id
			if _, err = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("resume_from").Update(task); err != nil {
				return false
			}
			if scalar(args["balanceTime"]) == "" {
				args["balanceTime"] = rawValue(old.Created / 1000)
			}
			if _, err = e.writeOnce(ctx, task, token, a.Name, old.Id, args); err != nil {
				_ = e.saveTask(task, "blocked", "还无法确认建账结果，请回复“查一下”核对同名账户和余额。", []message{{Role: "user", Content: old.Input}})
				return true
			}
			_ = e.saveTask(task, "complete", fmt.Sprintf("已创建%s账户，期初余额 %s %s。", name, utils.FormatAmount(balance), scalar(args["currency"])), nil)
			return true
		}
	}
	_ = e.saveTask(task, "complete", "没找到可以安全续办的上一笔。请告诉我要处理的账户和金额，我会先核对是否已记过。", nil)
	return true
}
