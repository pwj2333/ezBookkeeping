package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/stretchr/testify/require"
)

// Older tool-loop checks start at an explicit action. Keep the planning request
// separate so an unsolicited execute_action can never bypass classification.
func handleActionPlan(w http.ResponseWriter, r *http.Request) bool {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if !bytes.Contains(raw, []byte(`"tool_choice"`)) {
		return false
	}
	modelAnswer(w, "plan_turn", `{"kind":"action","task":0}`)
	return true
}

func modelAnswer(w http.ResponseWriter, name, body string) {
	answer := message{Role: "assistant", Content: body}
	if name != "" {
		call := toolCall{ID: randomID(), Type: "function"}
		call.Function.Name, call.Function.Arguments = name, body
		answer.Content, answer.ToolCalls = "", []toolCall{call}
	}
	_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
}

func TestStewardDraftAndInterruptions(t *testing.T) {
	e, db, token := setup(t)
	registerLedger(t, e)
	e.router.GET("/api/v1/accounts/list.json", func(c *gin.Context) { c.JSON(200, gin.H{"success": true, "result": []any{}}) })
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	conf := defaults()
	conf.Enabled, conf.AdminDirectWrite, conf.AllowPrivateURL, conf.Model = true, true, true, "test"
	auth, err := e.seal(token)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []message
			Choice   any `json:"tool_choice"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		last := payload.Messages[len(payload.Messages)-1]
		if payload.Choice == nil {
			if last.Role == "tool" && strings.Contains(last.Content, "仅查询") {
				modelAnswer(w, "execute_action", `{"name":"accounts_list","arguments":{}}`)
				return
			}
			if last.Role == "tool" {
				modelAnswer(w, "", "尚无账户。")
				return
			}
			modelAnswer(w, "execute_action", `{"name":"accounts_create","arguments":{"name":"不要建","category":1}}`)
			return
		}
		switch last.Content {
		case "想开户，备注测试卡，期初 $4,000.00":
			modelAnswer(w, "plan_turn", `{"kind":"account","task":0,"fields":{"comment":"测试卡","balance":"4000.00"}}`)
		case "什么是活期":
			modelAnswer(w, "plan_turn", `{"kind":"reply","task":0,"answer":"活期可以随时存取。"}`)
		case "先查余额":
			modelAnswer(w, "plan_turn", `{"kind":"query","task":0}`)
		case "更正为 $4,053.65":
			require.Contains(t, payload.Messages[0].Content, "测试卡")
			modelAnswer(w, "plan_turn", `{"kind":"account","task":1,"fields":{"balance":"4053.65"}}`)
		case "银行账户":
			require.Contains(t, payload.Messages[0].Content, "4053.65")
			modelAnswer(w, "plan_turn", `{"kind":"account","task":1,"fields":{"category":"2"}}`)
		case "取消测试":
			_, err := e.enqueue(1, "web", "", "session", randomID(), "取消", "Asia/Shanghai", auth)
			require.NoError(t, err)
			modelAnswer(w, "plan_turn", `{"kind":"account","task":0,"fields":{"name":"取消测试","category":"1"}}`)
		case "你好":
			modelAnswer(w, "execute_action", `{"name":"accounts_create","arguments":{"name":"错误","category":1}}`)
		default:
			modelAnswer(w, "plan_turn", `{"kind":"clarify","task":0,"missing":"金额","answer":"要记多少？例如 20 元。"}`)
		}
	}))
	defer server.Close()
	conf.BaseURL = server.URL
	setConfig(t, e, conf)
	send := func(input string) models.AssistantTask {
		task, err := e.enqueue(1, "web", "", "session", randomID(), input, "Asia/Shanghai", auth)
		require.NoError(t, err)
		e.tick(context.Background())
		var got models.AssistantTask
		_, err = db.ID(task.Id).Get(&got)
		require.NoError(t, err)
		require.NotEmpty(t, got.Output)
		return got
	}
	first := send("想开户，备注测试卡，期初 $4,000.00")
	require.Equal(t, "blocked", first.Status)
	require.Contains(t, first.Output, "类型")
	require.NotEmpty(t, first.Draft)
	require.NotContains(t, first.Draft, "测试卡")
	require.Contains(t, send("？").Output, "类型")
	require.Contains(t, send("什么是活期").Output, "随时存取")
	require.Equal(t, "complete", send("先查余额").Status)
	require.Equal(t, "blocked", send("更正为 $4,053.65").Status)
	n, err := db.Count(new(models.Account))
	require.NoError(t, err)
	require.Zero(t, n)
	result := send("银行账户")
	require.Equal(t, "complete", result.Status, result.Output)
	require.Contains(t, result.Output, "4053.65 USD")
	require.Empty(t, result.Draft)
	require.Equal(t, "cancelled", send("取消测试").Status)
	require.Contains(t, send("你好").Output, "没有执行")
	require.Equal(t, "blocked", send("记午餐").Status)
	require.Contains(t, send("取消").Output, "取消")
	var accounts []models.Account
	require.NoError(t, db.Find(&accounts))
	require.Len(t, accounts, 1)
	require.Equal(t, "测试卡", accounts[0].Name)
	require.Equal(t, "测试卡", accounts[0].Comment)
	require.EqualValues(t, 405365, accounts[0].Balance)
	n, err = db.Count(new(models.Transaction))
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}
func TestStewardWecomBurstAndNotices(t *testing.T) {
	e, db, token := setup(t)
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	conf := defaults()
	conf.Enabled, conf.WecomEnabled, conf.WecomBotID, conf.WecomBotSecret = true, true, "bot", "test"
	setConfig(t, e, conf)
	tenant := wecomTenant(conf, "bot")
	actor := hash("wecom:" + tenant + ":sender")
	_, err := db.Insert(&models.AssistantBinding{Id: actor, Uid: 1, Channel: "wecom", Sender: "sender", Tenant: tenant, Timezone: "Asia/Shanghai"})
	require.NoError(t, err)
	text, _ := wecomContent([]byte(`{"msgtype":"voice","voice":{"content":"银行账户"}}`))
	require.Equal(t, "银行账户", text)
	var first *models.AssistantTask
	for i := 0; i < 10; i++ {
		msg, err := e.receiveBot("wecom", tenant, "sender", randomID(), fmt.Sprint(i), randomID())
		require.NoError(t, err)
		if i == 0 {
			first = msg
		}
	}
	require.True(t, e.mergeQueued(first))
	var task models.AssistantTask
	_, err = db.ID(first.Id).Get(&task)
	require.NoError(t, err)
	require.Len(t, strings.Split(task.Input, "\n"), 10)
	e.wecomConnected(conf)
	for i := 0; i < 2; i++ {
		e.wecomState.downSince = time.Now().Unix() - 61
		e.wecomConnected(conf)
	}
	n, err := db.Where("reply_state=?", "push").Count(new(models.AssistantTask))
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.NoError(t, e.saveTask(first, "complete", "仅补发", nil))
	for i := 0; i < 6; i++ {
		require.NoError(t, e.retryWecom(first.Id, "测试", false))
	}
	status := request(e, token, "GET", "/api/v1/assistant/status.json", "")
	require.Equal(t, 200, status.Code, status.Body.String())
	require.Contains(t, status.Body.String(), `"failed":1`)
	retry := request(e, token, "POST", "/api/v1/assistant/resend.json", jsonString(gin.H{"id": first.Id}))
	require.Equal(t, 200, retry.Code, retry.Body.String())
	var got models.AssistantTask
	_, err = db.ID(first.Id).Get(&got)
	require.NoError(t, err)
	require.Equal(t, "push", got.ReplyState)
	require.Equal(t, "complete", got.Status)
	require.True(t, got.ReplyPending)
}
