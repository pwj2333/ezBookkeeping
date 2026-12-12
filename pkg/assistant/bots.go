package assistant

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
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
	var content struct {
		Text string `json:"text"`
	}
	if event.Event.Message.Type != "text" {
		content.Text = "[暂不支持的消息类型，请发送文字或在网页导入票据]"
	} else if json.Unmarshal([]byte(event.Event.Message.Content), &content) != nil {
		c.Status(400)
		return
	}
	if event.Header.Tenant == "" || event.Event.Sender.ID.OpenID == "" || event.Event.Message.ID == "" {
		c.Status(400)
		return
	}
	if err = e.receiveBot("feishu", event.Header.Tenant+":"+conf.FeishuAppID, event.Event.Sender.ID.OpenID, event.Event.Message.ID, content.Text); err != nil {
		c.Status(503)
		return
	}
	c.JSON(200, gin.H{"code": 0})
}

func (e *Engine) wecom(c *gin.Context) {
	conf, err := e.loadConfig()
	if err != nil || !conf.WecomEnabled {
		c.Status(404)
		return
	}
	timestamp, nonce := c.Query("timestamp"), c.Query("nonce")
	if !validTimestamp(timestamp) || nonce == "" {
		c.Status(403)
		return
	}
	encrypted := c.Query("echostr")
	if c.Request.Method == "POST" {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		var outer struct {
			Encrypt string `xml:"Encrypt"`
		}
		if xml.NewDecoder(c.Request.Body).Decode(&outer) != nil {
			c.Status(400)
			return
		}
		encrypted = outer.Encrypt
	}
	if !same(c.Query("msg_signature"), wecomSignature(conf.WecomToken, timestamp, nonce, encrypted)) {
		c.Status(403)
		return
	}
	plain, err := decryptWecom(encrypted, conf.WecomAESKey, conf.WecomCorpID)
	if err != nil {
		c.Status(403)
		return
	}
	if c.Request.Method == "GET" {
		c.Data(200, "text/plain", plain)
		return
	}
	var msg struct {
		To      string `xml:"ToUserName"`
		From    string `xml:"FromUserName"`
		Type    string `xml:"MsgType"`
		Content string `xml:"Content"`
		ID      string `xml:"MsgId"`
		AgentID int64  `xml:"AgentID"`
	}
	if xml.Unmarshal(plain, &msg) != nil || msg.To != conf.WecomCorpID || msg.AgentID != conf.WecomAgentID {
		c.Status(400)
		return
	}
	if msg.Type == "event" {
		c.String(200, "success")
		return
	}
	if msg.Type != "text" {
		msg.Content = "[暂不支持的消息类型，请发送文字或在网页导入票据]"
	}
	if msg.ID == "" || msg.From == "" {
		c.Status(400)
		return
	}
	if err = e.receiveBot("wecom", conf.WecomCorpID+":"+strconv.FormatInt(conf.WecomAgentID, 10), msg.From, msg.ID, msg.Content); err != nil {
		c.Status(503)
		return
	}
	c.String(200, "success")
}

func (e *Engine) receiveBot(channel, tenant, sender, event, text string) error {
	e.inboxMu.Lock()
	defer e.inboxMu.Unlock()
	actor := hash(channel + ":" + tenant + ":" + sender)
	key := hash(channel + ":" + tenant + ":" + event)
	var existing models.AssistantTask
	found, err := e.db().NewSession(core.NewNullContext()).Where("event_key = ?", key).Get(&existing)
	if err != nil || found {
		return err
	}
	var binding models.AssistantBinding
	found, err = e.db().NewSession(core.NewNullContext()).ID(actor).Get(&binding)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	fields := strings.Fields(text)
	output := ""
	userID := binding.Uid
	timezone := binding.Timezone
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if len(fields) == 2 && (fields[0] == "绑定" || fields[0] == "bind") {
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
			output = "绑定成功。现在可以直接用文字查账、记账和管理账户；修改及删除会先请求确认。"
		}
	} else if !found {
		output = "请先登录 ezBookkeeping，进入 AI 助手 → 机器人绑定，生成绑定码后在此私聊发送。"
	} else if len(fields) == 2 && (fields[0] == "确认" || fields[0] == "取消" || fields[0] == "confirm" || fields[0] == "cancel") {
		err = e.confirm(binding.Uid, actor, fields[1], fields[0] == "确认" || fields[0] == "confirm")
		if err != nil {
			output = err.Error()
		} else {
			output = "已收到，结果稍后回复。"
		}
	} else if strings.HasPrefix(text, "[暂不支持") {
		output = "当前机器人支持文字对话。票据图片及文件请在 ezBookkeeping 导入页面处理。"
	}
	now := time.Now().UnixMilli()
	status := "pending"
	if output == "" {
		conf, err := e.loadConfig()
		if err != nil {
			return err
		}
		if !conf.Enabled {
			output = "AI 助手已停用。"
		}
		count, err := e.db().NewSession(core.NewNullContext()).Where("uid = ? AND created > ?", userID, now-int64(24*time.Hour/time.Millisecond)).Count(new(models.AssistantTask))
		if err != nil {
			return err
		}
		if count >= int64(conf.DailyLimit) {
			output = "已达到每日任务限额。"
		}
		active, err := e.db().NewSession(core.NewNullContext()).Where("uid = ? AND session = ? AND status IN (?, ?, ?)", userID, actor, "pending", "running", "waiting").Count(new(models.AssistantTask))
		if err != nil {
			return err
		}
		if active > 0 {
			output = "当前会话有任务执行中或待确认，请先完成或取消。"
		}
		if len(text) > 12000 || text == "" {
			output = "请发送长度在 1–12000 字节内的文字。"
		}
	}
	if output != "" {
		status = "complete"
	}
	// Sender routing is stored in Actor for unbound replies; the model never receives it.
	task := models.AssistantTask{Id: randomID(), EventKey: key, Uid: userID, Channel: channel, Actor: actor, Session: actor, Timezone: timezone, Input: text, Output: output, Status: status, Created: now, Updated: now, ReplyPending: output != ""}
	task.Auth = jsonString(map[string]string{"tenant": tenant, "sender": sender})
	if strings.HasPrefix(text, "绑定 ") || strings.HasPrefix(text, "bind ") {
		task.Input = "[绑定账号]"
	}
	if _, err = e.db().NewSession(core.NewNullContext()).Insert(&task); err != nil {
		found, _ := e.db().NewSession(core.NewNullContext()).Where("event_key = ?", key).Get(&existing)
		if found {
			return nil
		}
		return err
	}
	e.notify()
	return nil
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
	if e.db().NewSession(core.NewNullContext()).Where("channel <> ? AND reply_pending = ? AND reply_attempts < ? AND updated < ?", "web", true, 5, time.Now().Add(-5*time.Second).UnixMilli()).OrderBy("updated ASC").Limit(4).Find(&tasks) != nil {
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
		// WeCom text is limited to 2048 bytes; preserve UTF-8 and confirmation commands.
		if len(body) > 1900 {
			body = shortenReply(body, 1500) + "\n完整内容请登录 Web 助手核对。"
			if task.Status == "waiting" {
				var op models.AssistantOperation
				found, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND status = ?", task.Id, "waiting").Get(&op)
				if err != nil || !found {
					continue
				}
				body += "\n确认 " + op.Id + "\n取消 " + op.Id
			}
		}
		err = e.sendBot(ctx, conf, task.Channel, route["tenant"], route["sender"], body)
		task.ReplyPending = err != nil
		task.ReplyAttempts++
		task.Updated = time.Now().UnixMilli()
		_, _ = e.db().NewSession(core.NewNullContext()).ID(task.Id).Cols("reply_pending", "reply_attempts", "updated").Update(&task)
	}
}
func (e *Engine) sendBot(ctx context.Context, c Config, channel, tenant, sender, text string) error {
	if channel == "feishu" {
		if !c.FeishuEnabled || !strings.HasSuffix(tenant, ":"+c.FeishuAppID) {
			return errors.New("飞书配置已改变")
		}
		var token struct {
			Code  int    `json:"code"`
			Token string `json:"tenant_access_token"`
		}
		if err := platformRequest(ctx, "POST", "https://open.feishu.cn/open-apis/auth/v3/tenant_access_token/internal", map[string]string{"app_id": c.FeishuAppID, "app_secret": c.FeishuAppSecret}, "", &token); err != nil {
			return err
		}
		if token.Code != 0 || token.Token == "" {
			return errors.New("飞书认证失败")
		}
		var result struct {
			Code int `json:"code"`
		}
		if err := platformRequest(ctx, "POST", "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=open_id", map[string]string{"receive_id": sender, "msg_type": "text", "content": jsonString(map[string]string{"text": text})}, token.Token, &result); err != nil {
			return err
		}
		if result.Code != 0 {
			return errors.New("飞书发送失败")
		}
		return nil
	}
	if channel == "wecom" {
		if !c.WecomEnabled || tenant != c.WecomCorpID+":"+strconv.FormatInt(c.WecomAgentID, 10) {
			return errors.New("企微配置已改变")
		}
		var token struct {
			Code  int    `json:"errcode"`
			Token string `json:"access_token"`
		}
		query := url.Values{"corpid": {c.WecomCorpID}, "corpsecret": {c.WecomSecret}}
		if err := platformRequest(ctx, "GET", "https://qyapi.weixin.qq.com/cgi-bin/gettoken?"+query.Encode(), nil, "", &token); err != nil {
			return err
		}
		if token.Code != 0 || token.Token == "" {
			return errors.New("企微认证失败")
		}
		var result struct {
			Code        int    `json:"errcode"`
			InvalidUser string `json:"invaliduser"`
		}
		if err := platformRequest(ctx, "POST", "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token.Token), map[string]any{"touser": sender, "msgtype": "text", "agentid": c.WecomAgentID, "text": map[string]string{"content": text}, "enable_duplicate_check": 1, "duplicate_check_interval": 600}, "", &result); err != nil {
			return err
		}
		if result.Code != 0 || result.InvalidUser != "" {
			return errors.New("企微发送失败")
		}
		return nil
	}
	return errors.New("unknown channel")
}
