package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	State   string `json:"state"`
	Message string `json:"message"`
	Updated int64  `json:"updated"`
}

func (e *Engine) setWecomConnection(state, message string) {
	e.wecomMu.Lock()
	defer e.wecomMu.Unlock()
	e.wecomState = wecomConnectionState{State: state, Message: message, Updated: time.Now().Unix()}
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
		e.setWecomConnection("reconnecting", "连接中断，正在自动重连；任务不会重复执行")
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
	e.setWecomConnection("connected", "已连接企微，等待消息")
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
	ticker := time.NewTicker(2 * time.Second)
	heartbeat := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	defer heartbeat.Stop()
	sent := map[string]wecomSentReply{}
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
			if frame.Cmd == "" && frame.ErrorCode != nil {
				if upload.file != nil && frame.Headers.RequestID == upload.request {
					if err := e.advanceUpload(conn, &upload, frame); err != nil {
						upload.task.ReplyAttempts++
						if _, err = e.db().NewSession(core.NewNullContext()).ID(upload.task.Id).Cols("reply_attempts").Update(&upload.task); err != nil {
							return err
						}
						upload = wecomUpload{}
					}
					continue
				}
				if frame.Headers.RequestID == pingID {
					if *frame.ErrorCode != 0 {
						return errors.New("企微心跳失败")
					}
					pingID = ""
					continue
				}
				if reply, ok := sent[frame.Headers.RequestID]; ok {
					if *frame.ErrorCode != 0 {
						var task models.AssistantTask
						found, err := e.db().NewSession(core.NewNullContext()).ID(reply.TaskID).Get(&task)
						if err != nil {
							return err
						}
						if found {
							task.ReplyAttempts++
							task.ReplyPending = task.ReplyAttempts < 5
							if _, err = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_attempts", "reply_pending").Update(&task); err != nil {
								return err
							}
						}
						return fmt.Errorf("企微回复失败：%d", *frame.ErrorCode)
					}
					reply.Acknowledged = true
					sent[frame.Headers.RequestID] = reply
					if reply.Finish {
						if _, err := e.db().NewSession(core.NewNullContext()).ID(reply.TaskID).Cols("reply_pending").Update(&models.AssistantTask{ReplyPending: false}); err != nil {
							return err
						}
						delete(sent, frame.Headers.RequestID)
					}
				}
				continue
			}
			if err := e.receiveWecomFrame(conf, conn, frame); err != nil {
				return err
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
			if _, err := e.db().NewSession(core.NewNullContext()).ID(upload.task.Id).Cols("reply_attempts").Update(&models.AssistantTask{ReplyAttempts: 3}); err != nil {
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
		return nil
	}
	if msg.ID == "" || len(msg.ID) > 256 || msg.From.UserID == "" || len(msg.From.UserID) > 128 {
		return errors.New("企微消息身份无效")
	}
	if frame.Cmd == "aibot_event_callback" {
		if msg.Event.Type == "enter_chat" && (msg.ChatType == "" || msg.ChatType == "single") {
			return sendWecomFrame(conn, "aibot_respond_welcome_msg", frame.Headers.RequestID, map[string]any{"msgtype": "text", "text": map[string]string{"content": "你好，我是记账助手。请先在网页 AI 助手生成企微绑定码并发给我；绑定后可以查询、记账和管理数据。"}})
		}
		return nil
	}
	if msg.ChatType != "single" {
		return nil
	}
	text, files := wecomContent(frame.Body)
	_, err := e.receiveMedia("wecom", wecomTenant(conf, msg.BotID), msg.From.UserID, msg.ID, text, frame.Headers.RequestID, files)
	return err
}

func (e *Engine) pushWecomReplies(conf Config, conn *websocket.Conn, sent map[string]wecomSentReply, upload *wecomUpload) error {
	var tasks []models.AssistantTask
	if err := e.db().NewSession(core.NewNullContext()).Where("channel = ? AND reply_pending = ?", "wecom", true).OrderBy("created ASC").Limit(32).Find(&tasks); err != nil {
		return err
	}
	active := map[string]bool{}
	for _, task := range tasks {
		var route map[string]string
		if json.Unmarshal([]byte(task.Auth), &route) != nil {
			return errors.New("企微回复路由无效")
		}
		if route["tenant"] != wecomTenant(conf, conf.WecomBotID) || route["req_id"] == "" || time.Since(time.UnixMilli(task.Created)) >= 24*time.Hour {
			if _, err := e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_pending").Update(&models.AssistantTask{ReplyPending: false}); err != nil {
				return err
			}
			continue
		}
		reqID := route["req_id"]
		active[reqID] = true
		content, finish, err := e.wecomStream(&task)
		if err != nil {
			return err
		}
		if previous, ok := sent[reqID]; ok {
			if !previous.Acknowledged {
				if time.Since(previous.Sent) > 15*time.Second {
					return errors.New("企微回复确认超时")
				}
				continue
			}
			if previous.Content == content && previous.Finish == finish {
				continue
			}
		}
		if finish {
			if upload.task.Id == task.Id {
				continue
			}
			file, err := e.pendingExport(&task)
			if err != nil {
				return err
			}
			if file != nil {
				if upload.file != nil {
					continue
				}
				if task.ReplyAttempts >= 3 {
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
		if err := sendWecomFrame(conn, "aibot_respond_msg", reqID, body); err != nil {
			return err
		}
		sent[reqID] = wecomSentReply{TaskID: task.Id, Content: content, Finish: finish, Sent: time.Now()}
	}
	for reqID := range sent {
		if !active[reqID] {
			delete(sent, reqID)
		}
	}
	return nil
}
