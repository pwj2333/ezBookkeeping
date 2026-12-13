package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/stretchr/testify/require"
)

func TestConversationCorrectionConfirmationAndPreference(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled, conf.AllowPrivateURL, conf.AutoCreate = true, true, false
	conf.Model = "test"
	step, writes := 0, 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		var payload struct {
			Messages []message `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		step++
		answer := message{Role: "assistant", Content: "已创建农业银行账户，余额为 141030.59 元。"}
		if step < 3 {
			call := toolCall{ID: "create", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = `{"name":"accounts_create","arguments":{"name":"农业银行","balance":"141030.59","currency":"CNY","icon":"2","color":"2196f3","category":2,"type":1}}`
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		}
		if step == 2 {
			require.Contains(t, jsonString(payload.Messages), "人民币")
			require.Contains(t, jsonString(payload.Messages), "原确认已失效")
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer model.Close()
	conf.BaseURL = model.URL
	setConfig(t, e, conf)
	e.router.POST("/api/v1/accounts/add.json", func(c *gin.Context) {
		var args map[string]any
		require.NoError(t, c.ShouldBindJSON(&args))
		require.Equal(t, "14103059", args["balance"])
		writes++
		c.JSON(200, gin.H{"success": true, "result": gin.H{"id": "10", "balance": "14103059"}})
	})
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "conversation", "first", "创建农业银行，余额141030.59元", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.run(context.Background(), task)
	require.Equal(t, "waiting", task.Status)
	require.Contains(t, task.Output, "余额：141030.59")
	require.NotContains(t, task.Output, "clientSessionId")
	require.NotContains(t, task.Output, "balanceTime")
	require.NotContains(t, task.Output, "{")
	var old models.AssistantOperation
	_, err = db.Where("task_id = ?", task.Id).Get(&old)
	require.NoError(t, err)
	correction, err := e.enqueue(1, "web", "", "conversation", "currency", "人民币", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, task.Id, correction.FollowTaskId)
	e.tick(context.Background())
	var revised models.AssistantOperation
	_, err = db.Where("task_id = ? AND status = ?", task.Id, "waiting").Get(&revised)
	require.NoError(t, err)
	require.NotEmpty(t, revised.Id)
	require.NotEqual(t, old.Id, revised.Id)
	require.Error(t, e.confirm(1, "", old.Id, true))
	confirmed, err := e.enqueue(1, "web", "", "conversation", "confirm", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, task.Id, confirmed.FollowTaskId)
	duplicate, err := e.enqueue(1, "web", "", "conversation", "confirm", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, confirmed.Id, duplicate.Id)
	e.tick(context.Background())
	require.Equal(t, 1, writes)
	_, err = e.enqueue(1, "web", "", "conversation", "confirm-again", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.tick(context.Background())
	require.Equal(t, 1, writes)
	preference, err := e.enqueue(1, "web", "", "conversation", "memory", "记住：以后默认使用人民币", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Contains(t, preference.Output, "记住了")
	var messages []message
	require.NoError(t, e.addConversationContext(&models.AssistantTask{Uid: 1}, &messages))
	require.Contains(t, jsonString(messages), "以后默认使用人民币")
	messages = nil
	require.NoError(t, e.addConversationContext(&models.AssistantTask{Uid: 2}, &messages))
	require.NotContains(t, jsonString(messages), "以后默认使用人民币")
	_, err = e.enqueue(1, "web", "", "another-session", "forget", "清除偏好", "Asia/Shanghai", auth)
	require.NoError(t, err)
	count, err := db.Count(new(models.AssistantPreference))
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestBlockedConversationRemembersAnswerAndExpiredConfirmation(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled, conf.AllowPrivateURL = true, true
	conf.Model = "test"
	step := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		step++
		var payload struct {
			Messages []message `json:"messages"`
			Tools    []any     `json:"tools"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		answer := message{Role: "assistant", Content: "这个名称已经被使用。你希望改成什么名称？"}
		if step == 1 {
			call := toolCall{ID: "tag", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = `{"name":"tags_create","arguments":{"name":"旧名称"}}`
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		} else if step == 2 {
			require.Empty(t, payload.Tools)
		} else {
			require.Contains(t, jsonString(payload.Messages), "新名称")
			require.Contains(t, jsonString(payload.Messages), "旧名称")
			call := toolCall{ID: "revised", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = `{"name":"tags_create","arguments":{"name":"新名称"}}`
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer model.Close()
	conf.BaseURL = model.URL
	setConfig(t, e, conf)
	e.router.POST("/api/v1/transaction/tags/add.json", func(c *gin.Context) {
		c.JSON(400, gin.H{"success": false, "errorCode": 207001, "errorMessage": "name exists"})
	})
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "recover", "create", "创建旧名称标签", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.run(context.Background(), task)
	_, err = e.enqueue(1, "web", "", "recover", "ok", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.tick(context.Background())
	var blocked models.AssistantTask
	_, err = db.ID(task.Id).Get(&blocked)
	require.NoError(t, err)
	require.Equal(t, "blocked", blocked.Status)
	require.Contains(t, blocked.Output, "什么名称")
	answer, err := e.enqueue(1, "web", "", "recover", "answer", "新名称", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, task.Id, answer.FollowTaskId)
	e.tick(context.Background())
	var op models.AssistantOperation
	_, err = db.Where("task_id = ? AND status = ?", task.Id, "waiting").Get(&op)
	require.NoError(t, err)
	require.Contains(t, op.Arguments, "新名称")
	_, err = db.ID(op.Id).Cols("expires").Update(&models.AssistantOperation{Expires: time.Now().Add(-time.Minute).Unix()})
	require.NoError(t, err)
	_, err = e.enqueue(1, "web", "", "recover", "expired-ok", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	var expired models.AssistantOperation
	_, err = db.ID(op.Id).Get(&expired)
	require.NoError(t, err)
	require.Equal(t, "superseded", expired.Status)
	e.tick(context.Background())
	_, err = e.enqueue(1, "web", "", "recover", "cancel", "取消", "Asia/Shanghai", auth)
	require.NoError(t, err)
	var cancelled models.AssistantTask
	_, err = db.ID(task.Id).Get(&cancelled)
	require.NoError(t, err)
	require.Equal(t, "cancelled", cancelled.Status)
}

func TestAccountAmountNormalizationAndQueue(t *testing.T) {
	for _, value := range []string{"141030.59", "14103059"} {
		raw, err := normalizeArguments(findAction("accounts_create"), json.RawMessage(`{"name":"银行","category":2,"type":1,"icon":"2","color":"2196f3","currency":"CNY","balance":"`+value+`","subAccounts":[{"balance":"-12.34"}]}`), "test")
		require.NoError(t, err)
		require.Contains(t, string(raw), `"balance":"14103059"`)
		require.Contains(t, string(raw), `"balance":"-1234"`)
	}
	for _, value := range []string{"1.234", "9999999999999999999.99", "NaN", "1e3"} {
		_, err := normalizeArguments(findAction("accounts_create"), json.RawMessage(`{"balance":"`+value+`"}`), "test")
		require.Error(t, err)
	}
	command, id := confirmationIntent("确认 人民币")
	require.Empty(t, command)
	require.Empty(t, id)
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled = true
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "queue", "one", "第一项", "Asia/Shanghai", auth)
	require.NoError(t, err)
	queued, err := e.enqueue(1, "web", "", "queue", "two", "补充使用人民币", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, "queued", queued.Status)
	_, err = db.ID(task.Id).Cols("status").Update(&models.AssistantTask{Status: "complete"})
	require.NoError(t, err)
	e.processQueued()
	var resumed models.AssistantTask
	_, err = db.ID(queued.Id).Get(&resumed)
	require.NoError(t, err)
	require.Equal(t, "pending", resumed.Status)
	require.True(t, strings.Contains(resumed.Input, "人民币"))
}

func TestValidationFailureIsRepairedInternally(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled, conf.AllowPrivateURL = true, true
	conf.Model = "test"
	calls, writes := 0, 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		calls++
		var payload struct {
			Messages []message `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		answer := message{Role: "assistant", Content: "账户已创建，余额141030.59元。"}
		if calls <= 2 {
			call := toolCall{ID: "create", Type: "function"}
			call.Function.Name = "execute_action"
			icon := "999"
			if calls == 2 {
				icon = "2"
				require.Contains(t, jsonString(payload.Messages), "icon")
			}
			call.Function.Arguments = `{"name":"accounts_create","arguments":{"name":"农业银行","balance":"141030.59","currency":"CNY","icon":"` + icon + `","color":"#2196f3","category":2,"type":1}}`
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer model.Close()
	conf.BaseURL = model.URL
	setConfig(t, e, conf)
	e.router.POST("/api/v1/accounts/add.json", func(c *gin.Context) {
		var args map[string]any
		require.NoError(t, c.ShouldBindJSON(&args))
		require.Equal(t, "14103059", args["balance"])
		if args["icon"] == "999" {
			c.JSON(400, gin.H{"success": false, "errorCode": 200000, "errorMessage": "invalid icon"})
			return
		}
		writes++
		c.JSON(200, gin.H{"success": true})
	})
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "repair", "create", "创建农业银行，141030.59元", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.run(context.Background(), task)
	require.Equal(t, "waiting", task.Status)
	_, err = e.enqueue(1, "web", "", "repair", "confirm", "确认", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.tick(context.Background())
	var result models.AssistantTask
	_, err = db.ID(task.Id).Get(&result)
	require.NoError(t, err)
	require.Equal(t, "complete", result.Status, result.Output)
	require.Equal(t, 1, writes)
	require.Equal(t, 3, calls)
	allowed, _, err := e.canRepairWithoutConfirmation(task.Id, findAction("accounts_create"), `{"name":"农业银行","balance":"999.00","currency":"CNY","icon":"2","color":"2196f3","category":2,"type":1}`)
	require.NoError(t, err)
	require.False(t, allowed, "must not silently change the approved balance")
}
