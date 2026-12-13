package assistant

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
)

func validTimestamp(value string) bool {
	timestamp, err := strconv.ParseInt(value, 10, 64)
	delta := time.Now().Unix() - timestamp
	return err == nil && delta >= -300 && delta <= 300
}
func same(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func unpad(data []byte, block int) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty encrypted message")
	}
	n := int(data[len(data)-1])
	if n < 1 || n > block || n > len(data) {
		return nil, errors.New("invalid padding")
	}
	for _, b := range data[len(data)-n:] {
		if int(b) != n {
			return nil, errors.New("invalid padding")
		}
	}
	return data[:len(data)-n], nil
}

func decryptFeishu(encrypted, key string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil || len(raw) < 32 || (len(raw)-16)%16 != 0 {
		return nil, errors.New("invalid Feishu ciphertext")
	}
	digest := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(raw)-16)
	cipher.NewCBCDecrypter(block, raw[:16]).CryptBlocks(plain, raw[16:])
	return unpad(plain, 16)
}
func feishuSignature(timestamp, nonce, key string, body []byte) string {
	digest := sha256.Sum256(append([]byte(timestamp+nonce+key), body...))
	return hex.EncodeToString(digest[:])
}
func wecomSignature(token, timestamp, nonce, encrypted string) string {
	parts := []string{token, timestamp, nonce, encrypted}
	sort.Strings(parts)
	digest := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(digest[:])
}
func decryptWecom(encrypted, key, corp string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(key + "=")
	if err != nil || len(k) != 32 {
		return nil, errors.New("invalid WeCom key")
	}
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil || len(raw) == 0 || len(raw)%16 != 0 {
		return nil, errors.New("invalid WeCom ciphertext")
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, k[:16]).CryptBlocks(plain, raw)
	plain, err = unpad(plain, 32)
	if err != nil || len(plain) < 20 {
		return nil, errors.New("invalid WeCom message")
	}
	n := int(binary.BigEndian.Uint32(plain[16:20]))
	if n > len(plain)-20 || !same(string(plain[20+n:]), corp) {
		return nil, errors.New("WeCom receiver mismatch")
	}
	return plain[20 : 20+n], nil
}

func (e *Engine) feishu(c *gin.Context) {
	conf, err := e.loadConfig()
	if err != nil || !conf.FeishuEnabled {
		c.Status(404)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.Status(413)
		return
	}
	var envelope struct {
		Encrypt string `json:"encrypt"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		c.Status(400)
		return
	}
	rawBody := body
	if envelope.Encrypt != "" {
		body, err = decryptFeishu(envelope.Encrypt, conf.FeishuEncryptKey)
		if err != nil {
			c.Status(403)
			return
		}
	}
	var event struct {
		Type      string `json:"type"`
		Token     string `json:"token"`
		Challenge string `json:"challenge"`
		Header    struct {
			EventID   string `json:"event_id"`
			EventType string `json:"event_type"`
			Token     string `json:"token"`
			AppID     string `json:"app_id"`
			Tenant    string `json:"tenant_key"`
		} `json:"header"`
		Event struct {
			Sender struct {
				Type string `json:"sender_type"`
				ID   struct {
					OpenID string `json:"open_id"`
				} `json:"sender_id"`
			} `json:"sender"`
			Message struct {
				ID       string `json:"message_id"`
				ChatType string `json:"chat_type"`
				Type     string `json:"message_type"`
				Content  string `json:"content"`
			} `json:"message"`
		} `json:"event"`
	}
	if json.Unmarshal(body, &event) != nil {
		c.Status(400)
		return
	}
	// Feishu omits signature headers during URL verification, including encrypted challenges.
	// A challenge only echoes its value; it cannot enqueue business work.
	if event.Type == "url_verification" {
		if !same(event.Token, conf.FeishuVerifyToken) {
			c.Status(403)
			return
		}
		c.JSON(200, gin.H{"challenge": event.Challenge})
		return
	}
	timestamp, nonce := c.GetHeader("X-Lark-Request-Timestamp"), c.GetHeader("X-Lark-Request-Nonce")
	if !validTimestamp(timestamp) || nonce == "" || !same(c.GetHeader("X-Lark-Signature"), feishuSignature(timestamp, nonce, conf.FeishuEncryptKey, rawBody)) {
		c.Status(403)
		return
	}
	if !same(event.Header.Token, conf.FeishuVerifyToken) || event.Header.AppID != conf.FeishuAppID {
		c.Status(403)
		return
	}
	if event.Header.EventType != "im.message.receive_v1" || event.Event.Sender.Type != "user" || event.Event.Message.ChatType != "p2p" {
		c.JSON(200, gin.H{"code": 0})
		return
	}
	text, files := feishuContent(event.Event.Message.Type, event.Event.Message.ID, event.Event.Message.Content)
	if event.Header.Tenant == "" || event.Event.Sender.ID.OpenID == "" || event.Event.Message.ID == "" {
		c.Status(400)
		return
	}
	if _, err = e.receiveMedia("feishu", event.Header.Tenant+":"+conf.FeishuAppID, event.Event.Sender.ID.OpenID, event.Event.Message.ID, text, "", files); err != nil {
		c.Status(503)
		return
	}
	c.JSON(200, gin.H{"code": 0})
}

// The credential fingerprint separates smart bots from legacy application bindings and key rotations.
func wecomTenant(c Config, botID string) string {
	if c.WecomMode == "websocket" {
		return "aibot-ws:" + hash(c.WecomBotID + ":" + c.WecomBotSecret)[:16] + ":" + botID
	}
	return "aibot:" + hash(c.WecomAESKey + ":" + c.WecomToken)[:16] + ":" + botID
}

func encryptWecom(plain []byte, key string) (string, error) {
	k, err := base64.StdEncoding.DecodeString(key + "=")
	if err != nil || len(k) != 32 {
		return "", errors.New("invalid WeCom key")
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	data := make([]byte, 20, 20+len(plain)+32)
	if _, err = rand.Read(data[:16]); err != nil {
		return "", err
	}
	binary.BigEndian.PutUint32(data[16:20], uint32(len(plain)))
	// Internal smart bots use an empty receiveid, not the enterprise Corp ID.
	data = append(data, plain...)
	padding := 32 - len(data)%32
	data = append(data, bytes.Repeat([]byte{byte(padding)}, padding)...)
	cipher.NewCBCEncrypter(block, k[:16]).CryptBlocks(data, data)
	return base64.StdEncoding.EncodeToString(data), nil
}

func wecomReply(c *gin.Context, conf Config, reply any) {
	encrypted, err := encryptWecom([]byte(jsonString(reply)), conf.WecomAESKey)
	if err != nil {
		c.Status(500)
		return
	}
	timestamp := time.Now().Unix()
	nonce := c.Query("nonce")
	c.JSON(200, gin.H{"encrypt": encrypted, "msgsignature": wecomSignature(conf.WecomToken, strconv.FormatInt(timestamp, 10), nonce, encrypted), "timestamp": timestamp, "nonce": nonce})
}

func (e *Engine) wecom(c *gin.Context) {
	conf, err := e.loadConfig()
	if err != nil || !conf.WecomEnabled || conf.wecomSocket() {
		c.Status(404)
		return
	}
	timestamp, nonce := c.Query("timestamp"), c.Query("nonce")
	if !validTimestamp(timestamp) || nonce == "" || len(nonce) > 256 {
		c.Status(403)
		return
	}
	encrypted := c.Query("echostr")
	if c.Request.Method == "POST" {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		var outer struct {
			Encrypt string `json:"encrypt"`
		}
		if json.NewDecoder(c.Request.Body).Decode(&outer) != nil {
			c.Status(400)
			return
		}
		encrypted = outer.Encrypt
	}
	if !same(c.Query("msg_signature"), wecomSignature(conf.WecomToken, timestamp, nonce, encrypted)) {
		c.Status(403)
		return
	}
	plain, err := decryptWecom(encrypted, conf.WecomAESKey, "")
	if err != nil {
		c.Status(403)
		return
	}
	if c.Request.Method == "GET" {
		c.Data(200, "text/plain", plain)
		return
	}
	var msg struct {
		ID       string `json:"msgid"`
		BotID    string `json:"aibotid"`
		ChatType string `json:"chattype"`
		From     struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Type string `json:"msgtype"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
		Stream struct {
			ID string `json:"id"`
		} `json:"stream"`
		Event struct {
			Type string `json:"eventtype"`
		} `json:"event"`
	}
	if json.Unmarshal(plain, &msg) != nil || msg.ID == "" || len(msg.ID) > 256 || msg.BotID == "" || len(msg.BotID) > 80 || msg.From.UserID == "" || len(msg.From.UserID) > 128 {
		c.Status(400)
		return
	}
	if msg.Type == "event" {
		if msg.Event.Type == "enter_chat" && (msg.ChatType == "" || msg.ChatType == "single") {
			wecomReply(c, conf, gin.H{"msgtype": "text", "text": gin.H{"content": "你好，我是记账助手。请先在网页 AI 助手中生成企微绑定码并发给我；绑定后可以直接查询和记账，需要确认时按回复提示操作。"}})
		} else {
			c.Status(200)
		}
		return
	}
	if msg.ChatType != "single" {
		c.Status(200)
		return
	}
	tenant := wecomTenant(conf, msg.BotID)
	actor := hash("wecom:" + tenant + ":" + msg.From.UserID)
	var task *models.AssistantTask
	if msg.Type == "stream" {
		task = &models.AssistantTask{}
		found, lookupErr := e.db().NewSession(core.NewNullContext()).Where("id = ? AND actor = ? AND channel = ?", msg.Stream.ID, actor, "wecom").Get(task)
		if lookupErr != nil {
			c.Status(503)
			return
		}
		if !found {
			c.Status(403)
			return
		}
	} else {
		text := msg.Text.Content
		if msg.Type != "text" {
			text = "[暂不支持的消息类型]"
		}
		task, err = e.receiveBot("wecom", tenant, msg.From.UserID, msg.ID, text)
		if err != nil {
			c.Status(503)
			return
		}
	}
	content, finish, err := e.wecomStream(task)
	if err != nil {
		c.Status(503)
		return
	}
	wecomReply(c, conf, gin.H{"msgtype": "stream", "stream": gin.H{"id": task.Id, "finish": finish, "content": content}})
}

const inactiveBinding = "账号或机器人绑定已停用，请在网页核对。"

func (e *Engine) wecomStream(receipt *models.AssistantTask) (string, bool, error) {
	if receipt.Uid > 0 {
		user, err := services.Users.GetUserById(core.NewNullContext(), receipt.Uid)
		if err != nil {
			return "", false, err
		}
		var binding models.AssistantBinding
		found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ?", receipt.Actor, receipt.Uid).Get(&binding)
		if err != nil {
			return "", false, err
		}
		if user.Disabled || user.Deleted || !found || binding.Created > receipt.Created/1000 {
			return inactiveBinding, true, nil
		}
	}
	task := receipt
	if receipt.FollowTaskId != "" {
		task = &models.AssistantTask{}
		found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ? AND actor = ? AND channel = ?", receipt.FollowTaskId, receipt.Uid, receipt.Actor, receipt.Channel).Get(task)
		if err != nil {
			return "", false, err
		}
		if !found {
			return "原任务不存在，请在网页核对执行记录。", true, nil
		}
	}
	if task.Status == "pending" || task.Status == "running" || task.Status == "queued" {
		// ponytail: passive streams expire after six minutes. No credential-bearing response_url is stored.
		// Finish before that limit; unusually long work remains visible in the web execution log.
		elapsed := time.Since(time.UnixMilli(receipt.Created))
		if !isWecomSocketTask(receipt) && elapsed > 330*time.Second {
			return "任务仍在处理，请在网页 AI 助手的执行记录查看最终结果，不要重复提交。", true, nil
		}
		if task.Status == "queued" {
			return "补充已收到，上一项完成后会接着处理。", false, nil
		}
		if elapsed >= 8*time.Second {
			return progressText(task, elapsed), false, nil
		}
		return "已收到，正在处理，请稍候…", false, nil
	}
	content := task.Output
	if content == "" {
		content = "任务已结束，请在网页 AI 助手的执行记录核对结果。"
	}
	if len(content) > 20000 {
		content = shortenReply(content, 19500) + "\n完整内容请在网页执行记录查看。"
		if task.Status == "waiting" {
			var op models.AssistantOperation
			found, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND status = ?", task.Id, "waiting").Get(&op)
			if err != nil {
				return "", false, err
			}
			if found {
				content += "\n确认 " + op.Id + "\n取消 " + op.Id
			}
		}
	}
	return content, true, nil
}

func (e *Engine) receiveBot(channel, tenant, sender, event, text string, requestID ...string) (*models.AssistantTask, error) {
	id := ""
	if len(requestID) == 1 {
		id = requestID[0]
	}
	return e.receiveMedia(channel, tenant, sender, event, text, id, nil)
}
func (e *Engine) receiveMedia(channel, tenant, sender, event, text, requestID string, files []mediaRef) (*models.AssistantTask, error) {
	e.inboxMu.Lock()
	defer e.inboxMu.Unlock()
	actor := hash(channel + ":" + tenant + ":" + sender)
	key := hash(channel + ":" + tenant + ":" + event)
	route := map[string]string{"tenant": tenant, "sender": sender}
	socket := channel == "wecom" && strings.HasPrefix(tenant, "aibot-ws:") && requestID != ""
	if socket {
		route["req_id"] = requestID
	}
	var existing models.AssistantTask
	found, err := e.db().NewSession(core.NewNullContext()).Where("event_key = ?", key).Get(&existing)
	if err != nil {
		return nil, err
	}
	if found {
		if existing.Actor != actor {
			return nil, errors.New("event sender mismatch")
		}
		if socket && existing.ReplyPending {
			existing.Auth = jsonString(route)
			if _, err = e.db().NewSession(core.NewNullContext()).ID(existing.Id).Cols("auth").Update(&existing); err != nil {
				return nil, err
			}
		}
		return &existing, nil
	}
	var binding models.AssistantBinding
	found, err = e.db().NewSession(core.NewNullContext()).ID(actor).Get(&binding)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	fields := strings.Fields(text)
	output := ""
	userID := binding.Uid
	timezone := binding.Timezone
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if len(files) == 0 && len(fields) == 2 && (fields[0] == "绑定" || fields[0] == "bind") {
		err = e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
			var code models.AssistantLinkCode
			ok, err := s.Where("hash = ? AND channel = ? AND used = ? AND expires > ?", hash(fields[1]), channel, false, time.Now().Unix()).Get(&code)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("绑定码无效或已过期")
			}
			if found && binding.Uid != code.Uid {
				return errors.New("此平台身份已绑定其他账号，请先在原账号解绑")
			}
			count, err := s.Where("hash = ? AND used = ?", code.Hash, false).Cols("used").Update(&models.AssistantLinkCode{Used: true})
			if err != nil {
				return err
			}
			if count != 1 {
				return errors.New("绑定码已使用")
			}
			binding = models.AssistantBinding{Id: actor, Uid: code.Uid, Channel: channel, Tenant: tenant, Sender: sender, Timezone: code.Timezone, Created: time.Now().Unix()}
			if found {
				_, err = s.ID(actor).Cols("timezone").Update(&binding)
			} else {
				_, err = s.Insert(&binding)
			}
			if err == nil {
				userID = code.Uid
				timezone = code.Timezone
			}
			return err
		})
		if err != nil {
			output = "绑定失败：" + err.Error()
		} else {
			output = "绑定成功。现在可以直接查账、记账和管理账户，也可以发送票据或账单，核对预览后回复“确认导入”。"
		}
	} else if !found {
		output = "请先登录 ezBookkeeping，进入 AI 助手 → 机器人绑定，生成绑定码后在此私聊发送。"
	} else if strings.HasPrefix(text, "[暂不支持") {
		output = "请发送文字、票据图片或账单文件。"
	} else if len(files) > 3 {
		output = "请每次最多发送三个附件。"
	} else if len(files) > 0 && text == "" {
		text = "预览附件"
	}
	now := time.Now().UnixMilli()
	status := "pending"
	if output == "" {
		conf, err := e.loadConfig()
		if err != nil {
			return nil, err
		}
		if !conf.Enabled {
			output = "AI 助手已停用。"
		}
		if len(text) > 12000 || text == "" {
			output = "请发送长度在 1–12000 字节内的文字。"
		}
	}
	if output != "" {
		status = "complete"
	}
	// Sender routing stays outside the model conversation.
	task := models.AssistantTask{Id: randomID(), EventKey: key, Uid: userID, Channel: channel, Actor: actor, Session: actor, Timezone: timezone, Input: text, Output: output, Status: status, Created: now, Updated: now, ReplyPending: socket || (channel == "feishu" && output != "")}
	task.Auth = jsonString(route)
	if socket {
		task.ReplyState = "queued"
	}
	if status == "pending" && len(files) > 0 {
		task.Media, err = e.seal(jsonString(files))
		if err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(text, "绑定 ") || strings.HasPrefix(text, "bind ") {
		task.Input = "[绑定账号]"
	}
	currentConfig, loadErr := e.loadConfig()
	if loadErr != nil {
		return nil, loadErr
	}
	err = e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
		if task.Status == "pending" {
			if err := routeConversation(s, &task); err != nil {
				return err
			}
			if task.Status == "pending" {
				count, err := s.Where("uid = ? AND created > ?", userID, now-int64(24*time.Hour/time.Millisecond)).Count(new(models.AssistantTask))
				if err != nil {
					return err
				}
				if count >= int64(currentConfig.DailyLimit) {
					task.Status, task.Output = "complete", "今天的处理次数已达上限，待确认和补充仍可继续，新的请求请稍后再发。"
				}
			}
			if channel == "feishu" && task.Status == "complete" && task.FollowTaskId == "" {
				task.ReplyPending = true
			}
		}
		_, err := s.Insert(&task)
		return err
	})
	if err != nil {
		found, _ := e.db().NewSession(core.NewNullContext()).Where("event_key = ?", key).Get(&existing)
		if found {
			return &existing, nil
		}
		return nil, err
	}
	e.notify()
	return &task, nil
}

func platformRequest(ctx context.Context, method, address string, body any, token string, result any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewBufferString(jsonString(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect disabled") }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("平台连接失败")
	}
	return readJSONResponse(resp, result)
}

func shortenReply(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}

func (e *Engine) deliverReplies(ctx context.Context) {
	var tasks []models.AssistantTask
	if e.db().NewSession(core.NewNullContext()).Where("channel = ? AND reply_pending = ? AND reply_attempts < ? AND updated < ?", "feishu", true, 5, time.Now().Add(-5*time.Second).UnixMilli()).OrderBy("updated ASC").Limit(4).Find(&tasks) != nil {
		return
	}
	conf, err := e.loadConfig()
	if err != nil {
		return
	}
	for _, task := range tasks {
		if task.Uid > 0 {
			user, userErr := services.Users.GetUserById(core.NewNullContext(), task.Uid)
			if userErr != nil {
				continue
			}
			if user.Disabled || user.Deleted {
				_, _ = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_pending").Update(&models.AssistantTask{ReplyPending: false})
				continue
			}
			var binding models.AssistantBinding
			found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ?", task.Actor, task.Uid).Get(&binding)
			if err != nil {
				continue
			}
			if !found {
				_, _ = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_pending").Update(&models.AssistantTask{ReplyPending: false})
				continue
			}
		}
		var route map[string]string
		if json.Unmarshal([]byte(task.Auth), &route) != nil {
			continue
		}
		body := task.Output
		if task.FollowTaskId != "" {
			content, finished, err := e.wecomStream(&task)
			if err != nil || !finished {
				continue
			}
			body = content
		}
		// Keep outbound Feishu replies concise while preserving confirmation commands.
		if len(body) > 18000 {
			body = shortenReply(body, 17000) + "\n完整内容请登录 Web 助手核对。"
			if task.Status == "waiting" {
				var op models.AssistantOperation
				found, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND status = ?", task.Id, "waiting").Get(&op)
				if err != nil || !found {
					continue
				}
				body += "\n确认 " + op.Id + "\n取消 " + op.Id
			}
		}
		err = e.sendBot(ctx, conf, &task, route["tenant"], route["sender"], body)
		task.ReplyPending = err != nil
		task.ReplyAttempts++
		task.Updated = time.Now().UnixMilli()
		_, _ = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_pending", "reply_attempts", "updated").Update(&task)
	}
}
func (e *Engine) sendBot(ctx context.Context, c Config, task *models.AssistantTask, tenant, sender, text string) error {
	if task.Channel == "feishu" {
		if !c.FeishuEnabled || !strings.HasSuffix(tenant, ":"+c.FeishuAppID) {
			return errors.New("飞书配置已改变")
		}
		token, err := feishuToken(ctx, c)
		if err != nil {
			return err
		}
		for {
			file, err := e.pendingExport(task)
			if err != nil {
				return err
			}
			if file == nil {
				break
			}
			if err = sendFeishuFile(ctx, token, sender, file); err != nil {
				if task.ReplyAttempts < 2 {
					return err
				}
				text = "文件已生成，但飞书未能接收。请在网页助手的执行记录中下载。"
				break
			}
			if err = e.markDelivered(file.ID); err != nil {
				return err
			}
		}
		var result struct {
			Code int `json:"code"`
		}
		if err := platformRequest(ctx, "POST", feishuBase+"im/v1/messages?receive_id_type=open_id", map[string]string{"receive_id": sender, "msg_type": "text", "content": jsonString(map[string]string{"text": text}), "uuid": hash(task.Id + text)[:32]}, token, &result); err != nil {
			return err
		}
		if result.Code != 0 {
			return errors.New("飞书发送失败")
		}
		return nil
	}
	return errors.New("unknown channel")
}
