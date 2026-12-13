package assistant

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
)

func fail(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"success": false, "message": message})
}
func ok(c *gin.Context, result any) { c.JSON(200, gin.H{"success": true, "result": result}) }
func uid(c *gin.Context) int64      { return core.WrapWebContext(c, nil).GetCurrentUid() }

func (e *Engine) Register(authenticated *gin.RouterGroup) {
	r := authenticated.Group("/assistant")
	r.Use(func(c *gin.Context) {
		claims := core.WrapWebContext(c, nil).GetTokenClaims()
		if claims == nil || claims.Type != core.USER_TOKEN_TYPE_NORMAL {
			fail(c, 403, "请使用正常登录会话")
			c.Abort()
			return
		}
		user, err := services.Users.GetUserById(core.NewNullContext(), claims.Uid)
		if err != nil || user.Disabled || user.Deleted {
			fail(c, 403, "用户已停用或不存在")
			c.Abort()
			return
		}
		limit := int64(128 << 10)
		if c.Request.Method == "POST" && c.Request.URL.Path == "/api/v1/assistant/attachments.json" {
			limit = 6 << 20
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	})
	r.GET("/status.json", e.status)
	r.GET("/settings.json", e.getSettings)
	r.POST("/settings.json", e.putSettings)
	r.POST("/test.json", e.testConnection)
	r.POST("/messages.json", e.enqueueWeb)
	r.GET("/tasks.json", e.listTasks)
	r.POST("/confirm.json", e.confirmWeb)
	r.POST("/resend.json", e.resend)
	r.POST("/binding.json", e.newBindingCode)
	r.POST("/unbind.json", e.unbind)
	r.GET("/files/:id", e.download)
	r.GET("/attachments.json", e.listAttachments)
	r.POST("/attachments.json", e.uploadAttachment)
	r.POST("/attachments/delete.json", e.deleteAttachment)
	e.router.POST("/integrations/feishu/events", e.feishu)
	e.router.GET("/integrations/wecom/events", e.wecom)
	e.router.POST("/integrations/wecom/events", e.wecom)
}

func (e *Engine) status(c *gin.Context) {
	conf, err := e.loadConfig()
	if err != nil {
		fail(c, 500, "配置读取失败")
		return
	}
	var bindings []models.AssistantBinding
	if err = e.db().NewSession(core.NewNullContext()).Where("uid = ?", uid(c)).Find(&bindings); err != nil {
		fail(c, 500, "绑定读取失败")
		return
	}
	var metrics map[string]int64
	if isAdmin(uid(c)) && conf.wecomSocket() {
		now := time.Now().In(time.FixedZone("UTC+8", 8*3600))
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
		metrics = map[string]int64{}
		for name, condition := range map[string]string{
			"received":   "created >= " + strconv.FormatInt(start, 10) + " AND input <> '[连接恢复]'",
			"sent":       "reply_at >= " + strconv.FormatInt(start, 10),
			"pending":    "reply_pending AND reply_state IN ('queued','retry','push','reconnect')",
			"failed":     "reply_state='failed'",
			"processing": "status IN ('pending','queued','running')",
		} {
			count, err := e.db().NewSession(core.NewNullContext()).Where("uid=? AND channel=? AND ("+condition+")", uid(c), "wecom").Count(new(models.AssistantTask))
			if err != nil {
				fail(c, 500, "无法读取企微消息统计")
				return
			}
			metrics[name] = count
		}
	}
	ok(c, gin.H{"wecomStats": metrics, "enabled": conf.Enabled, "admin": isAdmin(uid(c)), "uid": strconv.FormatInt(uid(c), 10), "bindings": bindings, "feishuEnabled": conf.FeishuEnabled, "wecomEnabled": conf.WecomEnabled, "wecomConnection": e.wecomConnection(conf), "actionCount": len(e.availableActions()), "adminDirectWrite": conf.AdminDirectWrite && isAdmin(uid(c))})
}

func maskConfig(c Config) Config {
	for _, field := range []*string{&c.APIKey, &c.FeishuAppSecret, &c.FeishuVerifyToken, &c.FeishuEncryptKey, &c.WecomToken, &c.WecomAESKey, &c.WecomBotSecret} {
		if *field != "" {
			*field = "********"
		}
	}
	return c
}
func keepSecrets(next *Config, old Config) {
	pairs := [][2]*string{{&next.APIKey, &old.APIKey}, {&next.FeishuAppSecret, &old.FeishuAppSecret}, {&next.FeishuVerifyToken, &old.FeishuVerifyToken}, {&next.FeishuEncryptKey, &old.FeishuEncryptKey}, {&next.WecomToken, &old.WecomToken}, {&next.WecomAESKey, &old.WecomAESKey}, {&next.WecomBotSecret, &old.WecomBotSecret}}
	for _, pair := range pairs {
		if *pair[0] == "********" {
			*pair[0] = *pair[1]
		}
	}
}
func (e *Engine) getSettings(c *gin.Context) {
	if !isAdmin(uid(c)) {
		fail(c, 403, "仅实例管理员可管理 AI 配置")
		return
	}
	conf, err := e.loadConfig()
	if err != nil {
		fail(c, 500, "配置读取失败")
		return
	}
	ok(c, maskConfig(conf))
}
func (e *Engine) putSettings(c *gin.Context) {
	if !isAdmin(uid(c)) {
		fail(c, 403, "仅实例管理员可管理 AI 配置")
		return
	}
	if e.config.SecretKeyNoSet {
		fail(c, 400, "部署时必须先设置独立随机 EBK_SECURITY_SECRET_KEY，才能保存加密凭据")
		return
	}
	var next Config
	if c.ShouldBindJSON(&next) != nil {
		fail(c, 400, "配置格式无效")
		return
	}
	old, err := e.loadConfig()
	if err != nil {
		fail(c, 500, "配置读取失败")
		return
	}
	keepSecrets(&next, old)
	next.BaseURL = strings.TrimRight(strings.TrimSpace(next.BaseURL), "/")
	next.Model = strings.TrimSpace(next.Model)
	next.VisionModel = strings.TrimSpace(next.VisionModel)
	if err = validateConfig(next); err != nil {
		fail(c, 400, err.Error())
		return
	}
	sealed, err := e.seal(jsonString(next))
	if err != nil {
		fail(c, 500, "配置加密失败")
		return
	}
	err = e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
		var row models.AssistantSettings
		found, err := s.ID(1).Get(&row)
		if err != nil {
			return err
		}
		if found {
			_, err = s.ID(1).Cols("encrypted").Update(&models.AssistantSettings{Encrypted: sealed})
		} else {
			_, err = s.Insert(&models.AssistantSettings{Id: 1, Encrypted: sealed})
		}
		return err
	})
	if err != nil {
		fail(c, 500, "配置保存失败")
		return
	}
	if old.WecomEnabled != next.WecomEnabled || old.WecomMode != next.WecomMode || wecomTenant(old, "") != wecomTenant(next, "") || e.wecomConnection(old).State == "error" {
		select {
		case e.wecomWake <- struct{}{}:
		default:
		}
	}
	ok(c, maskConfig(next))
}
func (e *Engine) testConnection(c *gin.Context) {
	if !isAdmin(uid(c)) {
		fail(c, 403, "仅实例管理员可测试模型")
		return
	}
	conf, err := e.loadConfig()
	if err != nil || conf.BaseURL == "" {
		fail(c, 400, "请先保存模型配置")
		return
	}
	messages := []message{{Role: "user", Content: "Call the list_actions tool exactly once. Do not execute any business action."}}
	answer, err := complete(c.Request.Context(), conf, messages, modelTools[:1])
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	if len(answer.ToolCalls) != 1 || answer.ToolCalls[0].Function.Name != "list_actions" {
		fail(c, 400, "模型没有按要求返回工具调用")
		return
	}
	messages = append(messages, answer, message{Role: "tool", ToolCallID: answer.ToolCalls[0].ID, Content: `{"success":true,"test":"ok"}`}, message{Role: "user", Content: "The tool succeeded. Reply briefly without another tool call."})
	answer, err = complete(c.Request.Context(), conf, messages, modelTools[:1])
	if err != nil || len(answer.ToolCalls) != 0 {
		fail(c, 400, "工具结果回传测试失败")
		return
	}
	info := "模型连接、工具调用及结果回传均成功。"
	if err := testVision(c.Request.Context(), conf); err != nil {
		info += "样图识别未通过，请检查视觉模型是否支持图片。"
	} else {
		info += "票据样图识别成功。"
	}
	ok(c, gin.H{"message": info})
}

func (e *Engine) enqueueWeb(c *gin.Context) {
	var req struct {
		Message   string `json:"message"`
		Session   string `json:"session"`
		RequestID string `json:"requestId"`
		Timezone  string `json:"timezone"`
	}
	if c.ShouldBindJSON(&req) != nil || len(req.Session) < 8 || len(req.Session) > 64 || len(req.RequestID) < 16 || len(req.RequestID) > 64 {
		fail(c, 400, "请求格式无效")
		return
	}
	auth, err := e.seal(core.WrapWebContext(c, nil).GetTokenStringFromHeader())
	if err != nil {
		fail(c, 500, "无法保存认证上下文")
		return
	}
	task, err := e.enqueue(uid(c), "web", "", req.Session, "web:"+req.RequestID, req.Message, req.Timezone, auth)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	ok(c, task)
}

func (e *Engine) enqueue(userID int64, channel, actor, session, event, text, timezone, auth string) (*models.AssistantTask, error) {
	e.inboxMu.Lock()
	defer e.inboxMu.Unlock()
	text = strings.TrimSpace(text)
	if len(text) == 0 || len(text) > 12000 {
		return nil, errors.New("消息长度须在 1–12000 字节内")
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, errors.New("时区无效")
	}
	conf, err := e.loadConfig()
	if err != nil || !conf.Enabled {
		return nil, errors.New("AI 助手未启用")
	}
	key := hash(channel + ":" + actor + ":" + event + ":" + jsonString(userID))
	var existing models.AssistantTask
	found, err := e.db().NewSession(core.NewNullContext()).Where("event_key = ?", key).Get(&existing)
	if err != nil {
		return nil, err
	}
	if found {
		return &existing, nil
	}
	now := time.Now().UnixMilli()
	task := &models.AssistantTask{Id: randomID(), EventKey: key, Uid: userID, Channel: channel, Actor: actor, Session: session, Timezone: timezone, Input: text, Status: "pending", Auth: auth, Created: now, Updated: now}
	if matches := webFilePattern.FindAllStringSubmatch(text, -1); len(matches) > 0 && !strings.Contains(text, "头像") && !strings.Contains(text, "图标") && !strings.Contains(text, "关联图片") {
		var files []mediaRef
		for _, match := range matches {
			files = append(files, mediaRef{FileID: match[1]})
		}
		task.Media, err = e.seal(jsonString(files))
		if err != nil {
			return nil, err
		}
	}
	err = e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
		if err := routeConversation(s, task); err != nil {
			return err
		}
		if task.Status == "pending" {
			count, err := s.Where("uid = ? AND created > ?", userID, now-int64(24*time.Hour/time.Millisecond)).Count(new(models.AssistantTask))
			if err != nil {
				return err
			}
			if count >= int64(conf.DailyLimit) {
				task.Status, task.Output = "complete", "今天的处理次数已达上限，待确认和补充仍可继续，新的请求请稍后再发。"
			}
		}
		_, err := s.Insert(task)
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
	return task, nil
}

func (e *Engine) listTasks(c *gin.Context) {
	var tasks []models.AssistantTask
	s := e.db().NewSession(core.NewNullContext()).Where("uid = ?", uid(c))
	if session := c.Query("session"); session != "" {
		s = s.And("session = ?", session)
	}
	if err := s.OrderBy("created DESC").Limit(50).Find(&tasks); err != nil {
		fail(c, 500, "任务读取失败")
		return
	}
	items := make([]gin.H, 0, len(tasks))
	for _, task := range tasks {
		operationTaskID := task.Id
		if task.FollowTaskId != "" {
			var parent models.AssistantTask
			found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ? AND channel = ? AND session = ?", task.FollowTaskId, task.Uid, task.Channel, task.Session).Get(&parent)
			if err == nil && found {
				task.Status, task.Output, operationTaskID = parent.Status, parent.Output, parent.Id
			}
		}
		var ops []models.AssistantOperation
		if err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND uid = ?", operationTaskID, uid(c)).OrderBy("created ASC").Find(&ops); err != nil {
			fail(c, 500, "操作记录读取失败")
			return
		}
		for i := range ops {
			if a := findAction(ops[i].Name); a != nil {
				ops[i].Description = strings.Split(a.Summary, "；")[0]
			}
			ops[i].Result = safeToolResult(ops[i].Result)
		}
		var draft string
		if task.Draft != "" && task.Status == "blocked" {
			data, err := e.open(task.Draft)
			var d dialogDraft
			if err == nil && json.Unmarshal([]byte(data), &d) == nil {
				draft = shortenReply(d.Input, 500)
			}
		}
		items = append(items, gin.H{"task": task, "draft": draft, "operations": ops})
	}
	ok(c, items)
}

func (e *Engine) confirmWeb(c *gin.Context) {
	var req struct {
		ID     string `json:"id"`
		Accept bool   `json:"accept"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, 400, "请求无效")
		return
	}
	if err := e.confirm(uid(c), "", req.ID, req.Accept); err != nil {
		fail(c, 400, err.Error())
		return
	}
	ok(c, true)
}
func (e *Engine) confirm(userID int64, actor, id string, accept bool) error {
	err := e.db().DoTransaction(core.NewNullContext(), func(s datastore.DatabaseSession) error {
		_, err := confirmTask(s, userID, actor, id, accept)
		return err
	})
	if err == nil {
		e.notify()
	}
	return err
}

// Bot confirmation and its stream receipt commit together, including on callback retries.
func confirmTask(s datastore.DatabaseSession, userID int64, actor, id string, accept bool) (string, error) {
	var op models.AssistantOperation
	found, err := s.Where("id = ? AND uid = ?", id, userID).Get(&op)
	if err != nil {
		return "", err
	}
	if !found || op.Status != "waiting" {
		return "", errors.New("确认动作不存在或已处理")
	}
	var task models.AssistantTask
	found, err = s.Where("id = ? AND uid = ?", op.TaskId, userID).Get(&task)
	if err != nil {
		return "", err
	}
	if !found || task.Status != "waiting" || (actor != "" && subtle.ConstantTimeCompare([]byte(actor), []byte(task.Actor)) != 1) {
		return "", errors.New("该确认不属于当前会话")
	}
	status, taskStatus, output := "cancelled", "cancelled", "操作已取消。"
	if accept {
		if op.Expires < time.Now().Unix() {
			return "", errors.New("确认已过期，请取消并重新发起")
		}
		status, taskStatus, output = "approved", "pending", ""
	}
	count, err := s.Where("id = ? AND status = ?", id, "waiting").Cols("status").Update(&models.AssistantOperation{Status: status})
	if err != nil {
		return "", err
	}
	if count != 1 {
		return "", errors.New("动作已被处理")
	}
	_, err = s.ID(task.Id).Cols("status", "output", "reply_pending", "updated").Update(&models.AssistantTask{Status: taskStatus, Output: output, ReplyPending: !accept && task.Channel == "feishu", Updated: time.Now().UnixMilli()})
	return task.Id, err
}

func (e *Engine) newBindingCode(c *gin.Context) {
	var req struct {
		Channel  string `json:"channel"`
		Timezone string `json:"timezone"`
	}
	if c.ShouldBindJSON(&req) != nil || (req.Channel != "feishu" && req.Channel != "wecom") {
		fail(c, 400, "请选择飞书或企微")
		return
	}
	if _, err := time.LoadLocation(req.Timezone); err != nil {
		fail(c, 400, "时区无效")
		return
	}
	code := randomID()
	row := models.AssistantLinkCode{Hash: hash(code), Uid: uid(c), Channel: req.Channel, Timezone: req.Timezone, Expires: time.Now().Add(10 * time.Minute).Unix()}
	if _, err := e.db().NewSession(core.NewNullContext()).Insert(&row); err != nil {
		fail(c, 500, "生成绑定码失败")
		return
	}
	ok(c, gin.H{"code": "绑定 " + code, "expires": row.Expires})
}
func (e *Engine) unbind(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, 400, "请求无效")
		return
	}
	if _, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ?", req.ID, uid(c)).Delete(new(models.AssistantBinding)); err != nil {
		fail(c, 500, "解绑失败")
		return
	}
	ok(c, true)
}

func (e *Engine) download(c *gin.Context) {
	var op models.AssistantOperation
	found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ? AND status = ?", c.Param("id"), uid(c), "complete").Get(&op)
	if err != nil || !found {
		fail(c, 404, "文件不存在")
		return
	}
	var data struct {
		FileBase64 string `json:"fileBase64"`
		FileName   string `json:"fileName"`
	}
	if json.Unmarshal([]byte(op.Result), &data) != nil || data.FileBase64 == "" {
		fail(c, 404, "该操作没有导出文件")
		return
	}
	file, err := base64.StdEncoding.DecodeString(data.FileBase64)
	if err != nil {
		fail(c, 500, "文件损坏")
		return
	}
	filename, contentType := "transactions.csv", "text/csv; charset=utf-8"
	if data.FileName == "transactions.tsv" {
		filename, contentType = "transactions.tsv", "text/tab-separated-values; charset=utf-8"
	}
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Data(200, contentType, file)
}
