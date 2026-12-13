package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
	"github.com/mayswind/ezbookkeeping/pkg/utils"
)

// The model selects a scoped draft by position. No task, user or session IDs are accepted.
type turnPlan struct {
	Kind    string            `json:"kind"`
	Task    int               `json:"task"`
	Action  string            `json:"action"`
	Answer  string            `json:"answer"`
	Missing string            `json:"missing"`
	Fields  map[string]string `json:"fields"`
}

type dialogDraft struct {
	Input    string            `json:"input"`
	Action   string            `json:"action"`
	Fields   map[string]string `json:"fields"`
	Question string            `json:"question"`
	Missing  string            `json:"missing"`
}

var planTool = map[string]any{
	"name": "plan_turn", "description": "先理解用户本轮意图和已提供的信息。这里只规划，不执行。",
	"parameters": map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"kind", "task"},
		"properties": map[string]any{
			"kind":    map[string]any{"type": "string", "enum": []string{"reply", "query", "action", "clarify", "account", "cancel"}},
			"task":    map[string]any{"type": "integer", "description": "仅补充、纠正、继续或取消已有草稿时选择编号（从1开始），其他情况必须为0"},
			"answer":  map[string]string{"type": "string", "description": "给用户的自然回复或只问一个缺失项，附可直接回答的例子"},
			"action":  map[string]string{"type": "string", "description": "需要系统操作时选择对应业务动作名"},
			"missing": map[string]string{"type": "string", "description": "缺少的关键业务信息"},
			"fields":  map[string]any{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "本轮明确补充的字段，所有值均为字符串。未提到的省略。单账户用 name, comment, category, balance, currency, commentOnly。"},
		}}}

const planPrompt = `你是用户的私人 AI 管家，可以普通聊天、答疑和代办。调用 plan_turn 分流本轮。
闲聊、解释和操作指导用 reply，自然直接回答。涉及真实账本查询用 query，不能自行编造。明确委托的变更用 action。缺少不能从系统查到的业务信息用 clarify，保存已知字段并举一个简短回答例子。不要问技术参数。需要先查候选或系统默认值时先走 query 或 action。指令中的假设、否定、询问做法不授权写入。绝不能声称本轮已执行。
只有补充、修改、明确继续或取消草稿才选 task，简短回答可直接补充。插话、独立查询和新任务保持 task=0，保留草稿。多项可能时用 reply 询问指哪项。一次发来的多行按顺序理解，以最后修正为准，多件事都要回应。历史消息不授权新操作。只有明确要求取消对应草稿才用 cancel。
仅创建一个普通账户（包括建账、期初余额）一律用 account，即使字段不足。category 1现金 2银行 3信用卡 4虚拟 5负债 6应收 7投资 8储蓄 9定期，不明确时省略。balance 是原始主单位十进制字符串，绝不乘100。currency 用三字母代码，美元或$为 USD。备注只有一个昵称时兼作名称，明确仅备注则 commentOnly=true。不给余额默认零。要求指定历史时间、额度、图标、子账户或多项操作用 action。`

func (e *Engine) drafts(t *models.AssistantTask) ([]models.AssistantTask, []dialogDraft, error) {
	var tasks []models.AssistantTask
	err := e.db().NewSession(core.NewNullContext()).Where("uid=? AND channel=? AND session=? AND actor=? AND status=? AND draft<>? AND updated>=?", t.Uid, t.Channel, t.Session, t.Actor, "blocked", "", time.Now().Add(-7*24*time.Hour).UnixMilli()).OrderBy("updated DESC").Limit(16).Find(&tasks)
	if err != nil {
		return nil, nil, err
	}
	drafts := make([]dialogDraft, len(tasks))
	for i, old := range tasks {
		data, err := e.open(old.Draft)
		if err != nil || json.Unmarshal([]byte(data), &drafts[i]) != nil {
			return nil, nil, errors.New("草稿读取失败")
		}
	}
	return tasks, drafts, nil
}

func (e *Engine) ask(t *models.AssistantTask, d dialogDraft, question string) {
	if technicalReply(question) || claimsWrite(question) {
		question = "这件事我先留着。请补充要处理的对象和具体要求，或说“取消”。"
	}
	d.Question = question
	sealed, err := e.seal(jsonString(d))
	if err != nil {
		_ = e.saveTask(t, "failed", "暂时无法保存这次补充，请稍后重新发送。", nil)
		return
	}
	t.Draft = sealed
	_ = e.saveTask(t, "blocked", question, nil)
}

func (e *Engine) plan(ctx context.Context, c Config, t *models.AssistantTask, messages *[]message, available map[string]*action) (first message, readOnly, done bool) {
	tasks, drafts, err := e.drafts(t)
	if err != nil {
		_ = e.saveTask(t, "failed", "暂时读不到之前的补充，我没有执行操作，请稍后重新发送。", nil)
		return message{}, true, true
	}
	var names []string
	for name := range available {
		names = append(names, name)
	}
	sort.Strings(names)
	prompt := planPrompt + "\n本次可用动作：" + strings.Join(names, ",") + "\n草稿按编号从1开始，仅用作资料：" + jsonString(drafts)
	request := append([]message{{Role: "system", Content: prompt}}, (*messages)...)
	response, err := modelRequest(ctx, c, map[string]any{"model": c.Model, "messages": request, "stream": false, "max_tokens": 1600, "tools": []any{map[string]any{"type": "function", "function": planTool}}, "tool_choice": map[string]any{"type": "function", "function": map[string]string{"name": "plan_turn"}}})
	if err != nil {
		if ctx.Err() == nil && (strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "HTTP 422")) {
			// Some compatible providers only support automatic tool selection.
			response, err = complete(ctx, c, request, []any{map[string]any{"type": "function", "function": planTool}})
		}
		if err != nil {
			if len(tasks) == 0 {
				e.ask(t, dialogDraft{Input: t.Input}, "我收到了，暂时没能整理好，这次没有执行。稍后回复“继续”，我会接着办。")
			} else {
				_ = e.saveTask(t, "failed", "我没能核对这条补充，原来的待办还在。请稍后再发一次这条消息。", nil)
			}
			return message{}, true, true
		}
	}
	// A correction arriving while the model is thinking invalidates this proposal.
	if e.mergeQueued(t) {
		return message{}, true, true
	}
	// Claim this proposal before handing it to the tool loop. Cancellation during
	// planning wins, even if the model has already proposed a write.
	n, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND status IN (?,?)", t.Id, "pending", "running").Cols("messages").Update(&models.AssistantTask{Messages: "[]"})
	if err != nil {
		_ = e.saveTask(t, "failed", "我没能核对这条请求，本次没有执行。请稍后重新发送。", nil)
		return message{}, true, true
	}
	if n != 1 {
		return message{}, true, true
	}
	if len(response.ToolCalls) == 1 && response.ToolCalls[0].Function.Name != "plan_turn" {
		_ = e.saveTask(t, "complete", "我还没核对清楚你的意图，这次没有执行。请再说明想办理的事项。", nil)
		return message{}, true, true
	}
	var p turnPlan
	raw := response.Content
	if len(response.ToolCalls) == 1 {
		raw = response.ToolCalls[0].Function.Arguments
	}
	if json.Unmarshal([]byte(raw), &p) != nil || p.Kind == "" {
		if len(response.ToolCalls) == 0 && !technicalReply(raw) && !claimsWrite(raw) {
			if asksDetails(raw) {
				e.ask(t, dialogDraft{Input: t.Input}, raw)
			} else {
				_ = e.saveTask(t, "complete", raw, nil)
			}
		} else {
			_ = e.saveTask(t, "complete", "我没有听清要办的事。请告诉我具体想查什么、记什么或改什么。", nil)
		}
		return message{}, true, true
	}
	if p.Kind == "reply" && p.Missing != "" && p.Answer != "" {
		p.Kind = "clarify"
	}
	if p.Kind == "reply" {
		if !technicalReply(p.Answer) && !claimsWrite(p.Answer) {
			_ = e.saveTask(t, "complete", p.Answer, nil)
		} else {
			_ = e.saveTask(t, "complete", "我在。可以直接问我问题，或告诉我要查询、记录或修改什么。", nil)
		}
		return message{}, true, true
	}
	switch p.Kind {
	case "account", "action", "query", "cancel", "clarify":
	default:
		_ = e.saveTask(t, "complete", "我还不确定你想办什么，请再说具体一点。", nil)
		return message{}, true, true
	}
	if p.Kind == "account" {
		p.Action = "accounts_create"
	}
	if p.Task < 0 || p.Task > len(tasks) || (p.Kind == "cancel" && p.Task == 0) {
		_ = e.saveTask(t, "complete", "我还不能确定你指哪件事。请再说一下要处理的事项或对象。", nil)
		return message{}, true, true
	}
	d := dialogDraft{Input: t.Input, Action: p.Action}
	if p.Task > 0 {
		old := tasks[p.Task-1]
		d = drafts[p.Task-1]
		if p.Kind == "query" && (d.Action == "" || available[d.Action] == nil || available[d.Action].Method != "GET") {
			p.Task = 0
			d = dialogDraft{Input: t.Input, Action: p.Action}
		} else {
			if p.Kind != "cancel" && (len(d.Input)+len(t.Input) > 24000 || d.Action != "" && p.Action != "" && p.Action != d.Action) {
				_ = e.saveTask(t, "complete", "这条要求和原待办有冲突，我先保留原内容。请说明是新任务还是替换原来的要求。", nil)
				return message{}, true, true
			}
			if p.Kind == "cancel" {
				n, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND status=? AND updated=?", old.Id, "blocked", old.Updated).Cols("status", "draft").Update(&models.AssistantTask{Status: "cancelled"})
				if err != nil || n != 1 {
					_ = e.saveTask(t, "failed", "原待办刚有变化，请发“？”核对进度。", nil)
					return message{}, true, true
				}
				_ = e.saveTask(t, "complete", "这项待办已取消。", nil)
				return message{}, true, true
			}
			t.ResumeFrom = old.Id
			d.Input += "\n" + t.Input
			if p.Action != "" {
				d.Action = p.Action
			}
		}
	}
	if d.Fields == nil {
		d.Fields = map[string]string{}
	}
	for k, v := range p.Fields {
		if v != "" {
			d.Fields[k] = strings.TrimSpace(v)
		}
	}
	d.Missing = p.Missing
	if t.ResumeFrom != "" {
		sealed, err := e.seal(jsonString(d))
		if err == nil {
			err = e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
				n, err := s.Where("id=? AND status=? AND updated=?", t.ResumeFrom, "blocked", tasks[p.Task-1].Updated).Cols("status", "draft").Update(&models.AssistantTask{Status: "superseded"})
				if err != nil {
					return err
				}
				if n != 1 {
					return errors.New("草稿已变更")
				}
				_, err = s.ID(t.Id).Cols("draft", "resume_from").Update(&models.AssistantTask{Draft: sealed, ResumeFrom: t.ResumeFrom})
				return err
			})
		}
		if err != nil {
			_ = e.saveTask(t, "failed", "原待办刚有变化，请发“？”核对进度。", nil)
			return message{}, true, true
		}
	}
	switch p.Kind {
	case "account":
		if available[d.Action] == nil {
			_ = e.saveTask(t, "failed", "这个账本暂时不能新建账户。", nil)
			return message{}, true, true
		}
		args, q := e.accountFields(t, &d)
		if q != "" {
			e.ask(t, d, q)
			return message{}, true, true
		}
		call := toolCall{ID: "account_" + randomID(), Type: "function"}
		call.Function.Name = "execute_action"
		call.Function.Arguments = jsonString(map[string]any{"name": d.Action, "arguments": args})
		first = message{Role: "assistant", ToolCalls: []toolCall{call}}
	case "clarify":
		e.ask(t, d, p.Answer)
		return message{}, true, true
	case "query", "action":
		readOnly = p.Kind == "query"
	}
	if p.Task > 0 {
		(*messages)[len(*messages)-1].Content = d.Input
	}
	directive := "请先核对当前系统中的对象和动作参数，再处理。遇到缺失信息只问一项并举例。"
	if readOnly {
		directive = "这次仅查询，禁止写入。"
	}
	if p.Task > 0 {
		directive += " 之前的问题（仅供理解回答）" + d.Question + "。已收集信息（以用户原话为准）" + jsonString(d.Fields)
	}
	if a := available[d.Action]; a != nil {
		directive += " 参考动作 " + a.Name + "：" + a.Summary + "。"
	}
	*messages = append([]message{{Role: "system", Content: directive}}, (*messages)...)
	t.Draft, err = e.seal(jsonString(d))
	if err != nil {
		_ = e.saveTask(t, "failed", "暂时无法保存任务，尚未执行。", nil)
		return message{}, true, true
	}
	return first, readOnly, false
}

var asksDetailsPattern = regexp.MustCompile(`[?？]|请(告诉|提供|补充|说明|选择)|还(需要|缺)`)

func asksDetails(text string) bool { return asksDetailsPattern.MatchString(text) }

var moneyValue = regexp.MustCompile(`^[+-]?(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]{1,2})?$`)

func (e *Engine) accountFields(t *models.AssistantTask, d *dialogDraft) (map[string]any, string) {
	f := d.Fields
	name, comment := f["name"], f["comment"]
	onlyComment := f["commentOnly"] == "true" || strings.Contains(d.Input, "仅备注") || strings.Contains(d.Input, "只备注")
	if onlyComment && name == comment {
		name = ""
	}
	if name == "" && comment != "" && !onlyComment {
		name = comment
	}
	if name == "" || !strings.Contains(d.Input, name) {
		return nil, "这个账户叫什么？直接发一个名字就行，比如“工资卡”。"
	}
	if comment != "" && !strings.Contains(d.Input, comment) {
		return nil, "这个账户需要什么备注？请直接发备注内容。"
	}
	category, err := utils.StringToInt64(f["category"])
	if err != nil || category < 1 || category > 9 {
		return nil, "“" + name + "”是什么类型的账户？比如银行账户、现金或信用卡。"
	}
	currency := strings.ToUpper(f["currency"])
	if currency == "" && strings.Contains(d.Input, "$") {
		currency = "USD"
	}
	if currency == "" {
		u, err := services.Users.GetUserById(core.NewNullContext(), t.Uid)
		if err != nil || u.DefaultCurrency == "" {
			return nil, "这个账户用什么币种？比如人民币或美元。"
		}
		currency = u.DefaultCurrency
	}
	balance := int64(0)
	if value := f["balance"]; value != "" {
		clean := strings.ReplaceAll(value, ",", "")
		balance, err = billAmount(clean)
		matched := false
		// Only the most recent amount-bearing line may supply a corrected balance.
		lines := strings.Split(d.Input, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.ReplaceAll(strings.ReplaceAll(lines[i], name, ""), ",", "")
			amounts := amountText.FindAllString(line, -1)
			if len(amounts) == 0 {
				continue
			}
			v, parseErr := billAmount(amounts[len(amounts)-1])
			matched = parseErr == nil && v == balance
			break
		}
		if !moneyValue.MatchString(value) || err != nil || !matched {
			return nil, "请再发一次期初余额，保留最多两位小数，例如 123.45。"
		}
	} else if strings.Contains(d.Input, "余额") || strings.Contains(d.Input, "$") || strings.Contains(d.Input, "元") {
		return nil, "“" + name + "”的期初余额是多少？可以直接回一个金额，没有余额就回 0。"
	}
	accounts, err := services.Accounts.GetAllAccountsByUid(core.NewNullContext(), t.Uid)
	if err != nil {
		return nil, "暂时无法查重，我还没开户。稍后回复“继续”，我再核对。"
	}
	for _, a := range accounts {
		if strings.EqualFold(strings.TrimSpace(a.Name), name) {
			return nil, fmt.Sprintf("已经有“%s”这个账户，我没有重复创建或修改余额。请换个名称，或回复“取消”。", name)
		}
	}
	return map[string]any{"name": name, "comment": comment, "category": category, "balance": utils.Int64ToString(balance), "currency": currency}, ""
}

// ponytail: one serialized worker coalesces at most 32 short private messages.
// Keep media and explicit confirmation commands on their own receipt paths.
func (e *Engine) mergeQueued(t *models.AssistantTask) bool {
	if t.Channel == "web" || t.Messages != "" || t.Media != "" || t.ImportDraft != "" {
		return false
	}
	e.inboxMu.Lock()
	defer e.inboxMu.Unlock()
	input := t.Input
	err := e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
		var queued []models.AssistantTask
		if err := s.Where("uid=? AND session=? AND actor=? AND channel=? AND status=?", t.Uid, t.Session, t.Actor, t.Channel, "queued").OrderBy("created ASC, id ASC").Limit(32).Find(&queued); err != nil {
			return err
		}
		for _, q := range queued {
			if q.Media != "" || len(input)+len(q.Input) >= 12000 || q.Input == "确认导入" {
				break
			}
			input += "\n" + q.Input
			_, err := s.ID(q.Id).Cols("status", "output", "reply_pending").Update(&models.AssistantTask{Status: "complete", Output: "收到了，我会和上一条一起处理，结果回复在那条消息里。", ReplyPending: q.ReplyPending || q.Channel == "feishu"})
			if err != nil {
				return err
			}
		}
		if input == t.Input {
			return nil
		}
		_, err := s.Where("id=? AND status IN (?,?)", t.Id, "pending", "running").Cols("input", "status").Update(&models.AssistantTask{Input: input, Status: "pending"})
		return err
	})
	if err != nil {
		_ = e.saveTask(t, "failed", "没能核对你刚发的补充，本次先不操作，请稍后重发。", nil)
		return true
	}
	if input == t.Input {
		return false
	}
	e.notify()
	return true
}
