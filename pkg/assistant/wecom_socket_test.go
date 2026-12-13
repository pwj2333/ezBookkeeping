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
	"golang.org/x/net/websocket"
)

// Use a real local WebSocket handshake and wire frames, never live bot credentials.
func socketPeer(t *testing.T, e *Engine, conf Config) (*websocket.Conn, context.CancelFunc, <-chan error) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	closed := make(chan struct{})
	server := httptest.NewServer(websocket.Handler(func(conn *websocket.Conn) { accepted <- conn; <-closed }))
	wsConfig, err := websocket.NewConfig("ws"+strings.TrimPrefix(server.URL, "http"), server.URL)
	require.NoError(t, err)
	client, err := wsConfig.DialContext(context.Background())
	require.NoError(t, err)
	peer := <-accepted
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.serveWecomSocket(ctx, conf, client) }()
	t.Cleanup(func() { cancel(); _ = client.Close(); _ = peer.Close(); close(closed); server.Close() })
	return peer, cancel, done
}

func readSocketFrame(t *testing.T, conn *websocket.Conn) wecomFrame {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(40*time.Second)))
	var frame wecomFrame
	require.NoError(t, websocket.JSON.Receive(conn, &frame))
	return frame
}

func ackSocketFrame(t *testing.T, conn *websocket.Conn, frame wecomFrame, code int) {
	t.Helper()
	response := wecomFrame{Headers: frame.Headers, ErrorCode: &code}
	require.NoError(t, websocket.JSON.Send(conn, response))
}

func TestWecomFileDeliveryAcknowledgements(t *testing.T) {
	e, db, _ := setup(t)
	conf := defaults()
	conf.Enabled, conf.WecomEnabled, conf.WecomBotID, conf.WecomBotSecret = true, true, "bot", "test"
	setConfig(t, e, conf)
	tenant := wecomTenant(conf, "bot")
	actor := hash("wecom:" + tenant + ":sender")
	_, err := db.Insert(&models.AssistantBinding{Id: actor, Uid: 1, Channel: "wecom", Sender: "sender", Tenant: tenant, Timezone: "Asia/Shanghai"})
	require.NoError(t, err)
	task, err := e.receiveBot("wecom", tenant, "sender", "export", "导出流水", "req")
	require.NoError(t, err)
	op := models.AssistantOperation{Id: randomID(), Uid: 1, TaskId: task.Id, Name: "data_export", Status: "complete", Result: `{"fileName":"transactions.csv","fileBase64":"YSxiCg=="}`}
	_, err = db.Insert(&op)
	require.NoError(t, err)
	require.NoError(t, e.saveTask(task, "complete", "文件已生成", nil))
	conn, cancel, done := socketPeer(t, e, conf)
	subscribeSocket(t, conn, conf)
	for _, cmd := range []string{"aibot_upload_media_init", "aibot_upload_media_chunk", "aibot_upload_media_finish", "aibot_send_msg"} {
		frame := readSocketFrame(t, conn)
		require.Equal(t, cmd, frame.Cmd)
		if cmd == "aibot_upload_media_chunk" {
			require.Contains(t, string(frame.Body), "YSxiCg==")
		}
		if cmd == "aibot_send_msg" {
			require.Contains(t, string(frame.Body), `"chatid":"sender"`)
		}
		code := 0
		require.NoError(t, websocket.JSON.Send(conn, wecomFrame{Headers: frame.Headers, ErrorCode: &code, Body: json.RawMessage(`{"upload_id":"chunk","media_id":"file"}`)}))
	}
	reply := socketReply(t, conn, "req", true)
	ackSocketFrame(t, conn, reply, 0)
	var stored models.AssistantOperation
	_, err = db.ID(op.Id).Get(&stored)
	require.NoError(t, err)
	require.True(t, stored.Delivered)
	cancel()
	<-done
}

func subscribeSocket(t *testing.T, conn *websocket.Conn, conf Config) {
	t.Helper()
	frame := readSocketFrame(t, conn)
	require.Equal(t, "aibot_subscribe", frame.Cmd)
	var body map[string]string
	require.NoError(t, json.Unmarshal(frame.Body, &body))
	require.Equal(t, conf.WecomBotID, body["bot_id"])
	require.Equal(t, conf.WecomBotSecret, body["secret"])
	ackSocketFrame(t, conn, frame, 0)
}

func socketMessage(t *testing.T, conn *websocket.Conn, reqID, msgID, text string) {
	t.Helper()
	frame := wecomFrame{Cmd: "aibot_msg_callback", Body: json.RawMessage(jsonString(gin.H{"msgid": msgID, "aibotid": "bot", "chattype": "single", "from": gin.H{"userid": "sender"}, "msgtype": "text", "text": gin.H{"content": text}}))}
	frame.Headers.RequestID = reqID
	require.NoError(t, websocket.JSON.Send(conn, frame))
}

func socketReply(t *testing.T, conn *websocket.Conn, reqID string, finish bool) wecomFrame {
	t.Helper()
	frame := readSocketFrame(t, conn)
	require.Equal(t, "aibot_respond_msg", frame.Cmd)
	require.Equal(t, reqID, frame.Headers.RequestID)
	var body struct {
		Type   string `json:"msgtype"`
		Stream struct {
			Finish bool   `json:"finish"`
			ID     string `json:"id"`
		} `json:"stream"`
	}
	require.NoError(t, json.Unmarshal(frame.Body, &body))
	require.Equal(t, "stream", body.Type)
	require.Equal(t, finish, body.Stream.Finish)
	require.NotEmpty(t, body.Stream.ID)
	return frame
}

func TestWecomSocketConversationReconnectAndHeartbeat(t *testing.T) {
	e, db, _ := setup(t)
	conf := defaults()
	conf.Enabled, conf.WecomEnabled, conf.AllowPrivateURL = true, true, true
	conf.WecomBotID, conf.WecomBotSecret, conf.Model = "bot", "local-secret", "test"
	modelCalls, writes := 0, 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		modelCalls++
		answer := message{Role: "assistant", Content: "标签已创建。"}
		if modelCalls == 1 {
			call := toolCall{ID: "create-tag", Type: "function"}
			call.Function.Name, call.Function.Arguments = "execute_action", `{"name":"tags_create","arguments":{"name":"午饭"}}`
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer model.Close()
	conf.BaseURL = model.URL
	setConfig(t, e, conf)
	e.router.POST("/api/v1/transaction/tags/add.json", func(c *gin.Context) { writes++; c.JSON(200, gin.H{"success": true, "result": gin.H{"id": "1"}}) })
	_, err := db.Insert(&models.AssistantLinkCode{Hash: hash("binding-code"), Uid: 1, Channel: "wecom", Timezone: "Asia/Shanghai", Expires: time.Now().Add(time.Minute).Unix()})
	require.NoError(t, err)
	conn, cancel, done := socketPeer(t, e, conf)
	subscribeSocket(t, conn, conf)
	socketMessage(t, conn, "bind-request", "bind-message", "绑定 binding-code")
	frame := socketReply(t, conn, "bind-request", true)
	require.Contains(t, string(frame.Body), "绑定成功")
	ackSocketFrame(t, conn, frame, 0)
	socketMessage(t, conn, "create-request", "create-message", "创建午饭标签")
	frame = socketReply(t, conn, "create-request", false)
	ackSocketFrame(t, conn, frame, 0)
	e.tick(context.Background())
	frame = socketReply(t, conn, "create-request", true)
	require.Contains(t, string(frame.Body), "待确认")
	ackSocketFrame(t, conn, frame, 0)
	var op models.AssistantOperation
	found, err := db.Where("status = ?", "waiting").Get(&op)
	require.NoError(t, err)
	require.True(t, found)
	socketMessage(t, conn, "confirm-request", "confirm-message", "确认 "+op.Id)
	frame = socketReply(t, conn, "confirm-request", false)
	ackSocketFrame(t, conn, frame, 0)
	e.tick(context.Background())
	frame = socketReply(t, conn, "confirm-request", true)
	require.Contains(t, string(frame.Body), "标签已创建")
	require.Equal(t, 1, writes)
	// Disconnect before acknowledging the final receipt; the operation must not replay.
	cancel()
	<-done
	conn2, cancel2, done2 := socketPeer(t, e, conf)
	subscribeSocket(t, conn2, conf)
	frame = socketReply(t, conn2, "confirm-request", true)
	require.Contains(t, string(frame.Body), "标签已创建")
	ackSocketFrame(t, conn2, frame, 0)
	socketMessage(t, conn2, "duplicate-request", "confirm-message", "确认 "+op.Id)
	// The next outbound frame is the scheduled heartbeat, not a duplicated reply or operation.
	ping := readSocketFrame(t, conn2)
	require.Equal(t, "ping", ping.Cmd)
	ackSocketFrame(t, conn2, ping, 0)
	require.Equal(t, "connected", e.wecomConnection(conf).State)
	var task models.AssistantTask
	_, err = db.Where("follow_task_id = ?", op.TaskId).Get(&task)
	require.NoError(t, err)
	require.False(t, task.ReplyPending)
	require.Equal(t, 2, modelCalls)
	require.Equal(t, 1, writes)
	cancel2()
	<-done2
	// Reply errors retain the receipt for bounded retries without touching the business task.
	conn3, cancel3, done3 := socketPeer(t, e, conf)
	subscribeSocket(t, conn3, conf)
	socketMessage(t, conn3, "unsupported-request", "unsupported-message", "[暂不支持的消息类型]")
	frame = socketReply(t, conn3, "unsupported-request", true)
	ackSocketFrame(t, conn3, frame, 45009)
	socketMessage(t, conn3, "progress-request", "progress-message", "？")
	progress := socketReply(t, conn3, "progress-request", true)
	ackSocketFrame(t, conn3, progress, 0)
	var failedReply models.AssistantTask
	_, err = db.Where("event_key = ?", hash("wecom:"+wecomTenant(conf, "bot")+":unsupported-message")).Get(&failedReply)
	require.NoError(t, err)
	require.Equal(t, 1, failedReply.ReplyAttempts)
	require.True(t, failedReply.ReplyPending)
	require.Equal(t, "retry", failedReply.ReplyState)
	require.Greater(t, failedReply.NextReply, time.Now().UnixMilli())
	_, err = db.ID(failedReply.Id).Cols("next_reply").Update(&models.AssistantTask{})
	require.NoError(t, err)
	push := readSocketFrame(t, conn3)
	require.Equal(t, "aibot_send_msg", push.Cmd)
	require.Contains(t, string(push.Body), `"chatid":"sender"`)
	require.Contains(t, string(push.Body), "票据图片")
	ackSocketFrame(t, conn3, push, 0)
	require.Eventually(t, func() bool {
		var receipt models.AssistantTask
		_, err := db.ID(failedReply.Id).Get(&receipt)
		return err == nil && !receipt.ReplyPending && receipt.ReplyState == "sent"
	}, 3*time.Second, 20*time.Millisecond)
	cancel3()
	<-done3
	require.Equal(t, 1, writes)
}

func TestWecomSocketAuthenticationAndBoundaries(t *testing.T) {
	e, db, _ := setup(t)
	conf := defaults()
	conf.WecomEnabled = true
	require.Error(t, validateConfig(conf))
	conf.WecomBotID, conf.WecomBotSecret = "bot", "local-secret"
	require.NoError(t, validateConfig(conf))
	masked := maskConfig(conf)
	require.Equal(t, "********", masked.WecomBotSecret)
	keepSecrets(&masked, conf)
	require.Equal(t, conf, masked)
	setConfig(t, e, conf)
	require.Equal(t, 404, request(e, "", "POST", "/integrations/wecom/events", `{}`).Code)
	conn, cancel, done := socketPeer(t, e, conf)
	frame := readSocketFrame(t, conn)
	ackSocketFrame(t, conn, frame, 40014)
	require.ErrorIs(t, <-done, errWecomAuthentication)
	cancel()
	conn, cancel, done = socketPeer(t, e, conf)
	subscribeSocket(t, conn, conf)
	frame = wecomFrame{Cmd: "aibot_event_callback", Body: json.RawMessage(`{"aibotid":"bot","msgtype":"event","event":{"eventtype":"disconnected_event"}}`)}
	frame.Headers.RequestID = "disconnect"
	require.NoError(t, websocket.JSON.Send(conn, frame))
	require.ErrorIs(t, <-done, errWecomConnectionReplaced)
	cancel()
	frame.Cmd = "aibot_msg_callback"
	for _, body := range []string{
		`{"msgid":"group","aibotid":"bot","chattype":"group","from":{"userid":"sender"},"msgtype":"text","text":{"content":"test"}}`,
		`{"msgid":"compat","aibotid":"bot","chattype":"single","from":{"userid":"sender"},"compat_info":{"source":"ai_assistant"},"msgtype":"text","text":{"content":"test"}}`,
	} {
		frame.Body = json.RawMessage(body)
		require.NoError(t, e.receiveWecomFrame(conf, nil, frame))
	}
	frame.Body = json.RawMessage(`{"aibotid":"wrong-bot"}`)
	require.Error(t, e.receiveWecomFrame(conf, nil, frame))
	count, err := db.Count(new(models.AssistantTask))
	require.NoError(t, err)
	require.Zero(t, count)
	// Upgrade a saved pre-WebSocket configuration without silently changing its channel.
	sealed, err := e.seal(`{"wecomEnabled":false,"timeout":45,"maxSteps":12,"dailyLimit":100}`)
	require.NoError(t, err)
	_, err = db.ID(1).Cols("encrypted").Update(&models.AssistantSettings{Encrypted: sealed})
	require.NoError(t, err)
	legacy, err := e.loadConfig()
	require.NoError(t, err)
	require.Equal(t, "callback", legacy.WecomMode)
}
