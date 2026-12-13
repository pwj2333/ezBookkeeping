package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"golang.org/x/net/websocket"
)

const wecomSocketURL = "wss://openws.work.weixin.qq.com"

var errWecomConfigChanged = errors.New("企微配置已更新")
var errWecomConnectionReplaced = errors.New("连接被其他客户端替换，请停止其他连接后重新保存配置")
var errWecomAuthentication = errors.New("长连接认证失败，请检查 BotID 和 Secret 后重新保存配置")

type wecomConnectionState struct {
	State                 string `json:"state"`
	Message               string `json:"message"`
	Updated               int64  `json:"updated"`
	Heartbeat             int64  `json:"heartbeat"`
	LastReceived          int64  `json:"lastReceived"`
	LastReply             int64  `json:"lastReply"`
	Disconnected          int64  `json:"disconnected"`
	LastError             string `json:"lastError"`
	Reconnects            int    `json:"reconnects"`
	downSince, lastNotice int64
}

func (e *Engine) setWecomConnection(state, message string) {
	e.wecomMu.Lock()
	defer e.wecomMu.Unlock()
	s := &e.wecomState
	s.State, s.Message, s.Updated = state, message, time.Now().Unix()
	if state == "disabled" {
		s.downSince = 0
	}
	if state == "error" || state == "reconnecting" {
		if s.downSince == 0 {
			s.downSince, s.Disconnected = s.Updated, s.Updated
		}
		s.LastError = message
		log.Printf("assistant wecom state=%s reason=%s", state, message)
	}
}

func (e *Engine) wecomConnection(conf Config) wecomConnectionState {
	if !conf.WecomEnabled {
		return wecomConnectionState{State: "disabled", Message: "企微未启用"}
	}
	if !conf.wecomSocket() {
		return wecomConnectionState{State: "callback", Message: "当前使用 URL 回调"}
	}
	e.wecomMu.RLock()
	defer e.wecomMu.RUnlock()
	if e.wecomState.State == "" {
		return wecomConnectionState{State: "connecting", Message: "等待建立长连接"}
	}
	return e.wecomState
}

type wecomFrame struct {
	Cmd     string `json:"cmd,omitempty"`
	Headers struct {
		RequestID string `json:"req_id"`
	} `json:"headers"`
	Body      json.RawMessage `json:"body,omitempty"`
	ErrorCode *int            `json:"errcode,omitempty"`
}

func sendWecomFrame(conn *websocket.Conn, cmd, requestID string, body any) error {
	frame := wecomFrame{Cmd: cmd}
	frame.Headers.RequestID = requestID
	if body != nil {
		frame.Body = json.RawMessage(jsonString(body))
	}
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return websocket.JSON.Send(conn, frame)
}

func isWecomSocketTask(task *models.AssistantTask) bool {
	if task.Channel != "wecom" {
		return false
	}
	var route map[string]string
	return json.Unmarshal([]byte(task.Auth), &route) == nil && strings.HasPrefix(route["tenant"], "aibot-ws:") && route["req_id"] != ""
}

// ponytail: one connection per instance, matching the existing single worker deployment.
// The platform only permits one connection per BotID; use a lease before adding replicas.
func (e *Engine) wecomLoop(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		select {
		case <-e.wecomWake:
		default:
		}
		conf, err := e.loadConfig()
		if err != nil || !conf.wecomSocket() {
			e.setWecomConnection("disabled", "企微长连接未启用")
			select {
			case <-ctx.Done():
				return
			case <-e.wecomWake:
			case <-time.After(5 * time.Second):
			}
			continue
		}
		e.setWecomConnection("connecting", "正在连接企微")
		dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		wsConfig, err := websocket.NewConfig(wecomSocketURL, "https://openws.work.weixin.qq.com")
		var conn *websocket.Conn
		if err == nil {
			conn, err = wsConfig.DialContext(dialCtx)
		}
		cancel()
		if err == nil {
			err = e.serveWecomSocket(ctx, conf, conn)
			_ = conn.Close()
		}
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errWecomConfigChanged) {
			backoff = 5 * time.Second
			continue
		}
		if errors.Is(err, errWecomConnectionReplaced) || errors.Is(err, errWecomAuthentication) {
			e.setWecomConnection("error", err.Error())
			// Do not fight another client or hammer subscription with invalid credentials.
			select {
			case <-ctx.Done():
				return
			case <-e.wecomWake:
			}
			backoff = 5 * time.Second
			continue
		}
		reason := "网络连接中断"
		if err != nil && strings.HasPrefix(err.Error(), "企微心跳") {
			reason = err.Error()
		}
		e.setWecomConnection("reconnecting", reason+"，正在自动重连")
		if time.Since(time.Unix(e.wecomConnection(conf).Heartbeat, 0)) < 55*time.Second {
			backoff = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-e.wecomWake:
			backoff = 5 * time.Second
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
			if backoff > time.Minute {
				backoff = time.Minute
			}
		}
	}
}

type wecomSentReply struct {
	TaskID, Content      string
	Finish, Acknowledged bool
	Sent                 time.Time
}

func (e *Engine) serveWecomSocket(ctx context.Context, conf Config, conn *websocket.Conn) error {
	defer conn.Close()
	conn.MaxPayloadBytes = 1 << 20
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	subscription := randomID()
	if err := sendWecomFrame(conn, "aibot_subscribe", subscription, map[string]string{"bot_id": conf.WecomBotID, "secret": conf.WecomBotSecret}); err != nil {
		return err
	}
	if err := conn.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	var answer wecomFrame
	if err := websocket.JSON.Receive(conn, &answer); err != nil {
		return err
	}
	if answer.Headers.RequestID != subscription || answer.ErrorCode == nil || *answer.ErrorCode != 0 {
		return errWecomAuthentication
	}
	e.wecomConnected(conf)
	frames := make(chan wecomFrame, 16)
	readErrors := make(chan error, 1)
	readCtx, stopRead := context.WithCancel(ctx)
	readDone := make(chan struct{})
	defer func() { stopRead(); _ = conn.Close(); <-readDone }()
	go func() {
		defer close(readDone)
		for {
			if err := conn.SetReadDeadline(time.Now().Add(75 * time.Second)); err != nil {
				readErrors <- err
				return
			}
			var frame wecomFrame
			if err := websocket.JSON.Receive(conn, &frame); err != nil {
				readErrors <- err
				return
			}
			select {
			case frames <- frame:
			case <-readCtx.Done():
				return
			}
		}
	}()
	ticker := time.NewTicker(time.Second)
	heartbeat := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	defer heartbeat.Stop()
	sent := map[string]wecomSentReply{}
	defer func() {
		for _, reply := range sent {
			if reply.Finish && !reply.Acknowledged {
				// Give the original stream one reconnect, then use private delivery.
				n, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND reply_pending=? AND reply_state=?", reply.TaskID, true, "queued").Cols("reply_state").Update(&models.AssistantTask{ReplyState: "reconnect"})
				if err == nil && n == 0 {
					_ = e.retryWecom(reply.TaskID, "企微连接中断，尚未收到回执", false)
				}
			}
		}
	}()
	var upload wecomUpload
	pingID := ""
	pingAt := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.wecomWake:
			return errWecomConfigChanged
		case err := <-readErrors:
			return err
		case <-heartbeat.C:
			if pingID != "" {
				return errors.New("企微心跳响应超时")
			}
			pingID, pingAt = randomID(), time.Now()
			if err := sendWecomFrame(conn, "ping", pingID, nil); err != nil {
				return err
			}
		case frame := <-frames:
			if frame.ErrorCode != nil && frame.Cmd != "aibot_msg_callback" && frame.Cmd != "aibot_event_callback" {
				if upload.file != nil && frame.Headers.RequestID == upload.request {
					if err := e.advanceUpload(conn, &upload, frame); err != nil {
						upload.task.FileAttempts++
						if _, err = e.db().NewSession(core.NewNullContext()).ID(upload.task.Id).Cols("file_attempts").Update(&upload.task); err != nil {
							return err
						}
						upload = wecomUpload{}
					}
					continue
				}
				if pingID != "" && frame.Headers.RequestID == pingID {
					if *frame.ErrorCode != 0 {
						return errors.New("企微心跳失败")
					}
					pingID = ""
					e.wecomMu.Lock()
					e.wecomState.Heartbeat = time.Now().Unix()
					e.wecomMu.Unlock()
					continue
				}
				if reply, ok := sent[frame.Headers.RequestID]; ok {
					if reply.Acknowledged {
						continue
					}
					if *frame.ErrorCode != 0 {
						delete(sent, frame.Headers.RequestID)
						if err := e.retryWecom(reply.TaskID, fmt.Sprintf("企微未接受回复（%d）", *frame.ErrorCode), *frame.ErrorCode == 45009); err != nil {
							return err
						}
						continue
					}
					reply.Acknowledged = true
					sent[frame.Headers.RequestID] = reply
					if reply.Finish {
						if err := e.finishWecom(reply.TaskID, "sent", ""); err != nil {
							return err
						}
						delete(sent, frame.Headers.RequestID)
					}
				}
				continue
			}
			if err := e.receiveWecomFrame(conf, conn, frame); err != nil {
				if errors.Is(err, errWecomConnectionReplaced) {
					return err
				}
				log.Printf("assistant wecom event=%s stage=receive failed=%T", hash(frame.Headers.RequestID)[:12], err)
				continue
			}
		case <-ticker.C:
			current, err := e.loadConfig()
			if err != nil {
				return err
			}
			if !current.wecomSocket() || wecomTenant(current, "") != wecomTenant(conf, "") {
				return errWecomConfigChanged
			}
			if pingID != "" && time.Since(pingAt) > 15*time.Second {
				return errors.New("企微心跳响应超时")
			}
		}
		if upload.file != nil && time.Since(upload.sent) > 20*time.Second {
			if _, err := e.db().NewSession(core.NewNullContext()).ID(upload.task.Id).Cols("file_attempts").Update(&models.AssistantTask{FileAttempts: 3}); err != nil {
				return err
			}
			upload = wecomUpload{}
		}
		if err := e.pushWecomReplies(conf, conn, sent, &upload); err != nil {
			return err
		}
	}
}

func (e *Engine) receiveWecomFrame(conf Config, conn *websocket.Conn, frame wecomFrame) error {
	if frame.Cmd != "aibot_msg_callback" && frame.Cmd != "aibot_event_callback" {
		return nil
	}
	if frame.Headers.RequestID == "" || len(frame.Headers.RequestID) > 256 {
		return errors.New("企微请求标识无效")
	}
	var msg struct {
		ID       string `json:"msgid"`
		BotID    string `json:"aibotid"`
		ChatType string `json:"chattype"`
		Type     string `json:"msgtype"`
		From     struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
		Event struct {
			Type string `json:"eventtype"`
		} `json:"event"`
		Compat json.RawMessage `json:"compat_info"`
	}
	if json.Unmarshal(frame.Body, &msg) != nil || msg.BotID != conf.WecomBotID {
		return errors.New("企微机器人身份不匹配")
	}
	if frame.Cmd == "aibot_event_callback" && msg.Type == "event" && msg.Event.Type == "disconnected_event" {
		return errWecomConnectionReplaced
	}
	if len(msg.Compat) != 0 && string(msg.Compat) != "null" {
		log.Printf("assistant wecom event=%s stage=ignored reason=compat", hash(frame.Headers.RequestID)[:12])
		return nil
	}
	if msg.ID == "" || len(msg.ID) > 256 || msg.From.UserID == "" || len(msg.From.UserID) > 128 {
		return errors.New("企微消息身份无效")
	}
	if frame.Cmd == "aibot_event_callback" {
		if msg.Event.Type == "enter_chat" && (msg.ChatType == "" || msg.ChatType == "single") {
			return sendWecomFrame(conn, "aibot_respond_welcome_msg", frame.Headers.RequestID, map[string]any{"msgtype": "text", "text": map[string]string{"content": "你好，我是你的 AI 管家。可以直接提问、查账、发票据，或发“？”查看进度。首次使用请把网页 AI 助手生成的企微绑定码发给我。"}})
		}
		return nil
	}
	if msg.ChatType != "single" {
		log.Printf("assistant wecom event=%s stage=ignored reason=not_private", hash(frame.Headers.RequestID)[:12])
		return nil
	}
	text, files := wecomContent(frame.Body)
	event := hash(frame.Headers.RequestID)[:12]
	log.Printf("assistant wecom event=%s stage=received", event)
	task, err := e.receiveMedia("wecom", wecomTenant(conf, msg.BotID), msg.From.UserID, msg.ID, text, frame.Headers.RequestID, files)
	if err != nil {
		log.Printf("assistant wecom event=%s stage=inbox failed=%T", event, err)
		return sendWecomFrame(conn, "aibot_respond_msg", frame.Headers.RequestID, map[string]any{"msgtype": "stream", "stream": map[string]any{"id": randomID(), "finish": true, "content": "我收到了消息，但暂时无法核对进度。请稍后发“？”查询，先别重复提交。"}})
	}
	log.Printf("assistant wecom event=%s task=%s stage=stored", event, task.Id)
	e.wecomMu.Lock()
	e.wecomState.LastReceived = time.Now().Unix()
	e.wecomMu.Unlock()
	return nil
}

func (e *Engine) pushWecomReplies(conf Config, conn *websocket.Conn, sent map[string]wecomSentReply, upload *wecomUpload) error {
	var tasks []models.AssistantTask
	if err := e.db().NewSession(core.NewNullContext()).Where("channel=? AND reply_pending=? AND (next_reply IS NULL OR next_reply<=?)", "wecom", true, time.Now().UnixMilli()).OrderBy("created ASC").Limit(128).Find(&tasks); err != nil {
		return err
	}
	hasTimeout := false
	for id, prev := range sent {
		if prev.Acknowledged && time.Since(prev.Sent) > 10*time.Minute {
			delete(sent, id)
		}
		if !prev.Acknowledged && time.Since(prev.Sent) > 15*time.Second {
			delete(sent, id)
			hasTimeout = true
			if err := e.retryWecom(prev.TaskID, "等待企微回执超时", false); err != nil {
				return err
			}
		}
	}
	if hasTimeout {
		return nil
	}
	for _, task := range tasks {
		var route map[string]string
		if json.Unmarshal([]byte(task.Auth), &route) != nil || route["tenant"] != wecomTenant(conf, conf.WecomBotID) || route["req_id"] == "" || route["sender"] == "" || task.Actor != hash("wecom:"+route["tenant"]+":"+route["sender"]) || time.Since(time.UnixMilli(task.Created)) >= 24*time.Hour {
			if err := e.finishWecom(task.Id, "expired", "回复已过期或机器人已变更"); err != nil {
				return err
			}
			continue
		}
		reqID := route["req_id"]
		push := task.ReplyState == "push" || task.ReplyState == "retry" || time.Since(time.UnixMilli(task.Created)) >= 9*time.Minute
		if push && task.Uid == 0 {
			if err := e.finishWecom(task.Id, "expired", "未绑定私聊不能主动补发"); err != nil {
				return err
			}
			continue
		}
		if push {
			reqID = "push-" + task.Id + "-" + fmt.Sprint(task.ReplyAttempts)
		}
		if previous, ok := sent[route["req_id"]]; ok && !previous.Acknowledged {
			continue
		}
		if previous, ok := sent[reqID]; ok && !previous.Acknowledged {
			continue
		}
		content, finish, err := e.wecomStream(&task)
		if err != nil {
			if err := e.retryWecom(task.Id, "暂时无法读取结果", false); err != nil {
				return err
			}
			continue
		}
		if content == inactiveBinding {
			if err := e.finishWecom(task.Id, "expired", "绑定已经失效"); err != nil {
				return err
			}
			continue
		}
		if push && !finish {
			continue
		}
		if previous, ok := sent[reqID]; ok && previous.Content == content && previous.Finish == finish {
			continue
		}
		if finish {
			if upload.task.Id == task.Id {
				continue
			}
			file, err := e.pendingExport(&task)
			if err != nil {
				content = "我暂时无法发送附件。请在网页执行记录中查看结果。"
				file = nil
			}
			if file != nil {
				if upload.file != nil {
					continue
				}
				if task.FileAttempts >= 3 {
					content = "已生成文件，企微尚未确认接收。可在网页助手的执行记录中下载。"
				} else {
					*upload = wecomUpload{task: task, file: file, sender: route["sender"]}
					if err = upload.send(conn, "aibot_upload_media_init", map[string]any{"type": "file", "filename": file.Name, "total_size": len(file.Data), "total_chunks": (len(file.Data) + chunkBytes - 1) / chunkBytes}); err != nil {
						return err
					}
					continue
				}
			}
		}
		body := map[string]any{"msgtype": "stream", "stream": map[string]any{"id": task.Id, "finish": finish, "content": content}}
		cmd := "aibot_respond_msg"
		if push {
			if len(content) > 4000 {
				content = shortenReply(content, 3860) + "\n全文请在网页助手的执行记录中查看。"
			}
			cmd = "aibot_send_msg"
			body = map[string]any{"chatid": route["sender"], "chat_type": 1, "msgtype": "markdown", "markdown": map[string]string{"content": shortenReply(content, 4000)}}
		}
		if !e.wecomBudget(task.Actor, finish) {
			continue
		}
		if err := sendWecomFrame(conn, cmd, reqID, body); err != nil {
			return err
		}
		log.Printf("assistant wecom task=%s stage=send final=%t push=%t", task.Id, finish, push)
		sent[reqID] = wecomSentReply{TaskID: task.Id, Content: content, Finish: finish, Sent: time.Now()}
	}
	return nil
}
