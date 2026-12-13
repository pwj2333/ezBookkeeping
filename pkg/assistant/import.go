package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
	"github.com/mayswind/ezbookkeeping/pkg/utils"
	"github.com/mayswind/ezbookkeeping/pkg/validators"
)

type importDraft struct {
	Rows     []billRow
	Done     int
	Snapshot string
	Attempt  int
}
type importPlan struct {
	Items         []*models.TransactionCreateRequest
	Indices       []int
	Accounts      map[string]int64
	Categories    map[string]int64
	NewAccounts   map[string]string
	NewCategories map[string]int64
}

func categoryKey(t models.TransactionType, name string) string {
	return strconv.Itoa(int(t)-1) + " " + name
}

func billAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if len(s) == 0 || len(s) > 18 || strings.TrimLeft(s, "+-") == "." {
		return 0, errBillFormat
	}
	amount, err := utils.ParseAmount(s)
	if err != nil || amount < models.MinimumTransactionAmount || amount > models.MaximumTransactionAmount {
		return 0, errBillFormat
	}
	return amount, nil
}

func billTime(row billRow, zone *time.Location) (int64, int16) {
	if row.Offset != nil {
		zone = time.FixedZone("", int(*row.Offset)*60)
	}
	for _, layout := range []string{time.DateTime, "2006-01-02 15:04", time.DateOnly, "2006/1/2 15:04:05", "2006/1/2", "1/2/06 15:04", time.RFC3339} {
		if date, err := time.ParseInLocation(layout, row.Date, zone); err == nil {
			_, offset := date.Zone()
			return date.Unix(), int16(offset / 60)
		}
	}
	return 0, 0
}
func accountType(name string) int {
	switch {
	case strings.Contains(name, "现金"):
		return 1
	case strings.Contains(name, "信用卡"):
		return 3
	case strings.Contains(name, "银行") || strings.Contains(name, "储蓄卡"):
		return 2
	}
	return 4
}

func planBill(task *models.AssistantTask, d *importDraft, page int) (*importPlan, string, error) {
	c := core.NewNullContext()
	user, err := services.Users.GetUserById(c, task.Uid)
	if err != nil || user.FeatureRestriction.Contains(core.USER_FEATURE_RESTRICTION_TYPE_IMPORT_TRANSACTION) {
		return nil, "", errors.New("当前账本还不能导入流水，未写入账目。")
	}
	accounts, err := services.Accounts.GetAllAccountsByUid(c, task.Uid)
	if err != nil {
		return nil, "", err
	}
	categories, err := services.TransactionCategories.GetAllCategoriesByUid(c, task.Uid, 0, -1)
	if err != nil {
		return nil, "", err
	}
	p := &importPlan{Accounts: map[string]int64{}, Categories: map[string]int64{}, NewAccounts: map[string]string{}, NewCategories: map[string]int64{}}
	currencies := map[string]string{}
	parents := map[string]int64{}
	put := func(m map[string]int64, name string, id int64, hidden bool) {
		if _, ok := m[name]; ok || hidden {
			m[name] = -1
		} else {
			m[name] = id
		}
	}
	defaultAccount := ""
	for _, a := range accounts {
		put(p.Accounts, a.Name, a.AccountId, a.Hidden || a.Type != models.ACCOUNT_TYPE_SINGLE_ACCOUNT)
		currencies[a.Name] = a.Currency
		if a.AccountId == user.DefaultAccountId && !a.Hidden {
			defaultAccount = a.Name
		}
	}
	for _, cat := range categories {
		key := categoryKey(models.TransactionType(cat.Type)+1, cat.Name)
		if cat.ParentCategoryId == 0 {
			put(parents, key, cat.CategoryId, cat.Hidden)
		} else {
			put(p.Categories, key, cat.CategoryId, cat.Hidden)
		}
	}
	zone, err := time.LoadLocation(task.Timezone)
	if err != nil {
		return nil, "", err
	}
	seen := map[string]bool{}
	totals := map[string]int64{}
	var detail []string
	ignored, pending, duplicates := 0, 0, 0
	issue := ""
	for i := range d.Rows {
		row := &d.Rows[i]
		if row.Committed {
			continue
		}
		if row.Skip {
			ignored++
			continue
		}
		row.Account = strings.TrimSpace(row.Account)
		if row.Account == "" {
			row.Account = defaultAccount
		}
		if row.Currency == "" {
			row.Currency = currencies[row.Account]
			if row.Currency == "" {
				row.Currency = user.DefaultCurrency
			}
		}
		row.Currency = strings.ToUpper(row.Currency)
		if row.Type == 4 && row.ToCurrency == "" {
			row.ToCurrency = currencies[row.To]
			if row.ToCurrency == "" {
				row.ToCurrency = row.Currency
			}
		}
		row.Category = strings.TrimSpace(row.Category)
		amount, amountErr := billAmount(row.Amount)
		timestamp, offset := billTime(*row, zone)
		entry := &models.TransactionCreateRequest{Type: row.Type, Time: timestamp, UtcOffset: offset, SourceAccountId: p.Accounts[row.Account], SourceAmount: amount, Comment: row.Comment, TagIds: row.TagIDs}
		if row.Geo != nil {
			entry.GeoLocation = &models.TransactionGeoLocationRequest{Latitude: row.Geo.Latitude, Longitude: row.Geo.Longitude}
		}
		key := categoryKey(row.Type, row.Category)
		entry.CategoryId = p.Categories[key]
		if row.Type == 1 {
			entry.CategoryId = 0
		}
		checkAccount := func(name, currency string) string {
			if name == "" || utf8.RuneCountInString(name) > 64 {
				return "请告诉我使用哪个账户。"
			}
			if p.Accounts[name] < 0 {
				return "“" + name + "”重名、已隐藏或含子账户，请指定可用的具体账户。"
			}
			if _, ok := validators.AllCurrencyNames[currency]; !ok || (currencies[name] != "" && currencies[name] != currency) {
				return "请核对“" + name + "”的币种。"
			}
			if p.Accounts[name] == 0 {
				p.NewAccounts[name] = currency
				currencies[name] = currency
			}
			return ""
		}
		problem := ""
		switch {
		case row.Type < 1 || row.Type > 4:
			problem = "这是收入、支出还是转账？"
		case timestamp <= 0 || offset < -720 || offset > 840:
			problem = "这笔交易发生在哪一天？"
		case amountErr != nil:
			problem = "这笔金额是多少？"
		case row.Type != 1 && (row.Category == "" || utf8.RuneCountInString(row.Category) > 64):
			problem = "这笔记到哪个分类？"
		case entry.CategoryId < 0 || (entry.CategoryId == 0 && parents[key] < 0):
			problem = "这个分类有多个候选或已隐藏，请说明要用哪个分类。"
		case utf8.RuneCountInString(row.Comment) > 255:
			problem = "请把备注缩短到 255 字以内。"
		default:
			problem = checkAccount(row.Account, row.Currency)
		}
		if row.Type == 4 && problem == "" {
			if row.To == "" || row.To == row.Account {
				problem = "请说明转入哪个不同的账户。"
			} else {
				problem = checkAccount(row.To, row.ToCurrency)
			}
			entry.DestinationAccountId = p.Accounts[row.To]
			if row.Received == "" && row.ToCurrency == row.Currency {
				row.Received = row.Amount
			}
			received, err := billAmount(row.Received)
			if err != nil {
				problem = "请说明实际到账金额。"
			}
			entry.DestinationAmount = received
		}
		label := map[models.TransactionType]string{1: "余额调整", 2: "收入", 3: "支出", 4: "转账"}[row.Type]
		line := fmt.Sprintf("%d. %s %s %s %s · %s %s", i+1, row.Date, label, row.Amount, row.Currency, row.Account, row.Category)
		if row.Type == 4 {
			line += " → " + row.To + " " + row.Received + " " + row.ToCurrency
		}
		if row.Comment != "" {
			line += " · " + shortenReply(strings.Join(strings.Fields(row.Comment), " "), 60)
		}
		if problem != "" {
			pending++
			line += "（待补充）"
			if issue == "" {
				issue = fmt.Sprintf("第 %d 行，%s", i+1, problem)
			}
		} else {
			signature := jsonString([]any{timestamp, row.Type, row.Account, row.To, amount, entry.DestinationAmount, row.Comment})
			duplicate := seen[signature]
			seen[signature] = true
			if !duplicate && entry.SourceAccountId > 0 {
				count, err := datastore.Container.UserDataStore.Choose(task.Uid).NewSession(c).Where("uid = ? AND deleted = ? AND type = ? AND account_id = ? AND transaction_time BETWEEN ? AND ? AND amount = ? AND related_account_id = ? AND comment = ?", task.Uid, false, row.Type, entry.SourceAccountId, utils.GetMinTransactionTimeFromUnixTime(timestamp), utils.GetMaxTransactionTimeFromUnixTime(timestamp), amount, entry.DestinationAccountId, row.Comment).Count(new(models.Transaction))
				if err != nil {
					return nil, "", err
				}
				duplicate = count > 0
			}
			if duplicate {
				duplicates++
				line += "（疑似重复，跳过）"
			} else {
				if entry.CategoryId == 0 && row.Type != 1 {
					p.NewCategories[key] = parents[key]
				}
				p.Items = append(p.Items, entry)
				p.Indices = append(p.Indices, i)
				totals[label+" "+row.Currency] += amount
			}
		}
		if i >= page*6 && i < (page+1)*6 {
			detail = append(detail, line)
		}
	}
	var summary []string
	for k, v := range totals {
		summary = append(summary, k+" "+utils.FormatAmount(v))
	}
	for name, currency := range p.NewAccounts {
		summary = append(summary, "新建账户 "+name+" "+currency)
	}
	for key := range p.NewCategories {
		summary = append(summary, "补建分类 "+key[2:])
	}
	sort.Strings(summary)
	text := fmt.Sprintf("导入预览 · 共 %d 行，预计导入 %d 笔", len(d.Rows), len(p.Items))
	if d.Done > 0 {
		text += fmt.Sprintf("，已导入 %d 笔", d.Done)
	}
	if pending > 0 {
		text += fmt.Sprintf("，待补充 %d 笔", pending)
	}
	if ignored+duplicates > 0 {
		text += fmt.Sprintf("，跳过 %d 笔（疑似重复 %d 笔，手动忽略 %d 笔）", ignored+duplicates, duplicates, ignored)
	}
	text += "\n" + strings.Join(summary, "，") + "\n" + strings.Join(detail, "\n")
	if len(d.Rows) > 6 {
		text += fmt.Sprintf("\n第 %d/%d 页，可回复“第2页”查看明细。", page+1, (len(d.Rows)+5)/6)
	}
	if issue != "" {
		return nil, text + "\n" + issue + " 补充后会重新预览。", nil
	}
	if len(p.Items) == 0 {
		return p, text + "\n没有需要导入的新流水。", nil
	}
	return p, text + "\n可以直接说要改哪里，核对后回复“确认导入”，或回复“取消”。", nil
}

func (e *Engine) resolveBill(ctx context.Context, task *models.AssistantTask, token string, d *importDraft, p *importPlan) error {
	create := func(action string, args map[string]any) (int64, error) {
		result, err := e.writeOnce(ctx, task, token, action, jsonString(args), args)
		var obj struct {
			Result struct {
				ID int64 `json:"id,string"`
			}
		}
		if err != nil || json.Unmarshal([]byte(result), &obj) != nil || obj.Result.ID <= 0 {
			return 0, errors.New("建账资料还需要核对")
		}
		return obj.Result.ID, nil
	}
	for name, currency := range p.NewAccounts {
		id, err := create("accounts_create", map[string]any{"category": accountType(name), "name": name, "currency": currency})
		if err != nil {
			return err
		}
		p.Accounts[name] = id
	}
	for key, parent := range p.NewCategories {
		args := map[string]any{"type": int(key[0] - '0'), "name": key[2:]}
		if parent == 0 {
			id, err := create("categories_create", args)
			if err != nil {
				return err
			}
			parent = id
		}
		args["parentId"] = utils.Int64ToString(parent)
		id, err := create("categories_create", args)
		if err != nil {
			return err
		}
		p.Categories[key] = id
	}
	for i, entry := range p.Items {
		row := d.Rows[p.Indices[i]]
		entry.SourceAccountId = p.Accounts[row.Account]
		if row.Type == 4 {
			entry.DestinationAccountId = p.Accounts[row.To]
		}
		if row.Type != 1 {
			entry.CategoryId = p.Categories[categoryKey(row.Type, row.Category)]
		}
	}
	return nil
}

func (e *Engine) commitBill(ctx context.Context, task *models.AssistantTask, token string, d *importDraft, p *importPlan) error {
	if err := e.resolveBill(ctx, task, token, d, p); err != nil {
		return err
	}
	for start := 0; start < len(p.Items); {
		// ponytail: 50 rows leave room for comments inside the existing 64 KiB action limit.
		end := min(start+50, len(p.Items))
		for end > start+1 && len(jsonString(p.Items[start:end])) > 62000 {
			end--
		}
		result, err := e.writeOnce(ctx, task, token, "transactions_import", fmt.Sprintf("%d/%d", d.Attempt, start), map[string]any{"transactions": p.Items[start:end]})
		var response struct {
			Result, Context models.TransactionImportResponse
		}
		if json.Unmarshal([]byte(result), &response) != nil {
			return errors.New("请先核对本批进度")
		}
		progress := response.Result
		if err != nil {
			progress = response.Context
		}
		if progress.TotalCount != end-start || progress.ImportedCount < 0 || progress.ImportedCount > end-start {
			return errors.New("本批进度尚未核实")
		}
		for _, idx := range p.Indices[start : start+progress.ImportedCount] {
			d.Rows[idx].Committed = true
		}
		d.Done += progress.ImportedCount
		if err != nil || !progress.Finished || progress.ImportedCount != end-start {
			return errors.New("部分流水尚未导入")
		}
		start = end
	}
	return nil
}

func (e *Engine) processImport(ctx context.Context, c Config, task *models.AssistantTask, token string) {
	var d importDraft
	var messages []message
	_ = json.Unmarshal([]byte(task.Messages), &messages)
	save := func(status, text string) {
		if status == "complete" || status == "failed" {
			task.ImportDraft, task.Media = "closed", ""
		} else if len(d.Rows) > 0 {
			encrypted, err := e.seal(jsonString(d))
			if err != nil {
				_ = e.saveTask(task, "failed", "预览暂时无法保存，请先核对现有账目。", nil)
				return
			}
			task.ImportDraft = encrypted
			task.Media = ""
		}
		_ = e.saveTask(task, status, text, nil)
	}
	if time.Since(time.UnixMilli(task.Created)) > 24*time.Hour {
		save("failed", "这份预览已过期。请重新发送账单，我会先核对重复流水。")
		return
	}
	request := ""
	if task.ImportDraft == "" {
		var refs []mediaRef
		plain, err := e.open(task.Media)
		if err != nil || json.Unmarshal([]byte(plain), &refs) != nil || len(refs) == 0 || len(refs) > 3 {
			save("failed", errDownload.Error())
			return
		}
		for _, ref := range refs {
			temporary := ref.FileID == ""
			if temporary {
				data, name, err := downloadMedia(ctx, c, task.Channel, ref)
				if err != nil {
					d.Rows = nil
					save("failed", errDownload.Error())
					return
				}
				file, err := e.storeAttachment(task.Uid, name, data)
				if err != nil {
					d.Rows = nil
					save("failed", err.Error())
					return
				}
				ref.FileID = file.Id
			}
			rows, err := e.parseBill(ctx, c, task, token, ref.FileID)
			if temporary {
				// The encrypted draft holds the parsed data. Release bot uploads so
				// repeated previews never exhaust the user's three web upload slots.
				_, _ = e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ?", ref.FileID, task.Uid).Delete(new(models.AssistantAttachment))
			}
			if err != nil {
				d.Rows = nil
				save("failed", err.Error())
				return
			}
			d.Rows = append(d.Rows, rows...)
		}
		if len(d.Rows) > 5000 {
			d.Rows = nil
			save("failed", "单次预览最多 5000 行，请分成多个文件发送。")
			return
		}
		if task.Input != "预览附件" && task.Input != "确认导入" {
			request, _, _ = strings.Cut(task.Input, "\n附件 ")
			if strings.Contains(request, "fileId=") {
				request = ""
			}
		}
	} else {
		plain, err := e.open(task.ImportDraft)
		if err != nil || json.Unmarshal([]byte(plain), &d) != nil {
			save("failed", "预览已失效，请重新发送原文件。")
			return
		}
		if len(messages) > 0 {
			request = strings.TrimSpace(messages[len(messages)-1].Content)
		}
	}
	confirm := task.ImportDraft != "" && request == "确认导入"
	page := 0
	note := ""
	var requestedPage int
	if n, err := fmt.Sscanf(request, "第%d页", &requestedPage); n == 1 && err == nil && request == fmt.Sprintf("第%d页", requestedPage) {
		page = max(0, min(requestedPage-1, (len(d.Rows)-1)/6))
	} else if !confirm && request != "" && request != "确认" && request != "继续" && request != "预览" {
		if err := correctBill(ctx, c, d.Rows, request); err != nil {
			note = "我没能确定要改哪里，以下是未更改的预览。\n"
		}
	}
	p, preview, err := planBill(task, &d, page)
	if err != nil {
		d.Snapshot = ""
		save("blocked", "暂时无法核对账户和分类，请稍后回复“继续”重新预览。")
		return
	}
	snapshot := hash(jsonString(p) + jsonString(d.Rows))
	if p == nil {
		d.Snapshot = ""
		save("blocked", note+preview)
		return
	}
	if len(p.Items) == 0 {
		save("complete", preview)
		return
	}
	if !confirm || d.Snapshot != snapshot {
		if confirm {
			note = "账本或预览有变动，请重新核对。\n"
		}
		d.Snapshot = snapshot
		save("blocked", note+preview)
		return
	}
	count, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND status IN (?,?)", task.Id, "running", "uncertain").Count(new(models.AssistantOperation))
	if err != nil || count != 0 {
		save("uncertain", "上一批结果仍需核对，没有重复提交。请先查看账目或取消本次导入。")
		return
	}
	d.Attempt++
	d.Snapshot = ""
	if err = e.commitBill(ctx, task, token, &d, p); err != nil {
		save("blocked", fmt.Sprintf("已核实导入 %d 笔，其余尚未确认。请回复“继续”重新核对剩余明细，或告诉我要改哪一行。", d.Done))
		return
	}
	save("complete", fmt.Sprintf("已导入 %d 笔，跳过 %d 笔。", d.Done, len(d.Rows)-d.Done))
}
