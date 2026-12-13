package assistant

import (
	"encoding/json"
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

func (e *Engine) wecomConnected(c Config) {
	e.setWecomConnection("connected", "已连接企微，等待消息")
	now := time.Now()
	e.wecomMu.Lock()
	state := &e.wecomState
	down := state.downSince
	notify := state.Heartbeat > 0 && down > 0 && now.Unix()-down > 60 && now.Unix()-state.lastNotice > 600
	if down > 0 {
		state.Reconnects++
	}
	if notify {
		state.lastNotice = now.Unix()
	}
	state.downSince = 0
	state.Heartbeat = now.Unix()
	e.wecomMu.Unlock()
	log.Print("assistant wecom stage=connected")
	if !notify {
		return
	}
	var bindings []models.AssistantBinding
	tenant := wecomTenant(c, c.WecomBotID)
	if err := e.db().NewSession(core.NewNullContext()).Where("channel=? AND tenant=?", "wecom", tenant).Find(&bindings); err != nil {
		return
	}
	for _, b := range bindings {
		id := randomID()
		notice := models.AssistantTask{Id: id, EventKey: hash("restore:" + id), Uid: b.Uid, Channel: "wecom", Actor: b.Id, Session: b.Id, Timezone: b.Timezone, Status: "complete", Input: "[连接恢复]", Output: "刚才企微连接中断，现在已恢复。如果有消息没收到回复，请发“？”查看最后收到的内容，再补充遗漏的信息。", ReplyState: "push", ReplyPending: true, Created: now.UnixMilli(), Updated: now.UnixMilli(), Auth: jsonString(map[string]string{"tenant": tenant, "sender": b.Sender, "req_id": id})}
		if _, err := e.db().NewSession(core.NewNullContext()).Insert(&notice); err != nil {
			log.Printf("assistant wecom stage=notice failed=%T", err)
		}
	}
}

func (e *Engine) finishWecom(id, state, reason string) error {
	t := models.AssistantTask{ReplyState: state, ReplyError: reason}
	if state == "sent" {
		t.ReplyAt = time.Now().UnixMilli()
	}
	_, err := e.db().NewSession(core.NewNullContext()).ID(id).Cols("reply_pending", "reply_state", "reply_error", "reply_at", "next_reply").Update(&t)
	if err == nil {
		e.wecomMu.Lock()
		if state == "sent" {
			e.wecomState.LastReply = t.ReplyAt / 1000
		}
		e.wecomMu.Unlock()
		log.Printf("assistant wecom task=%s stage=%s reason=%s", id, state, reason)
	}
	return err
}

func (e *Engine) retryWecom(id, reason string, limited bool) error {
	var t models.AssistantTask
	found, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND reply_pending=?", id, true).Get(&t)
	if err != nil || !found {
		return err
	}
	t.ReplyAttempts++
	delay := time.Second << min(t.ReplyAttempts, 8)
	if limited {
		delay = max(delay, time.Minute)
	}
	t.NextReply = time.Now().Add(delay).UnixMilli()
	t.ReplyState, t.ReplyError = "retry", reason
	if t.ReplyAttempts >= 6 {
		t.ReplyPending = false
		t.ReplyState = "failed"
	}
	log.Printf("assistant wecom task=%s stage=%s attempt=%d reason=%s", id, t.ReplyState, t.ReplyAttempts, reason)
	_, err = e.db().NewSession(core.NewNullContext()).ID(id).Cols("reply_attempts", "reply_pending", "reply_state", "reply_error", "next_reply").Update(&t)
	return err
}

// ponytail: one socket owns the rolling windows. Platform throttling also
// covers a process restart, which resets these local send counters.
func (e *Engine) wecomBudget(actor string, final bool) bool {
	if e.wecomCount == nil {
		e.wecomCount = map[string][]time.Time{}
	}
	times := e.wecomCount[actor]
	now := time.Now()
	for len(times) > 0 && now.Sub(times[0]) >= time.Hour {
		times = times[1:]
	}
	limit := 30
	if !final {
		limit = 15
	}
	if len(times) >= 1000 || len(times) >= limit && now.Sub(times[len(times)-limit]) < time.Minute {
		return false
	}
	e.wecomCount[actor] = append(times, now)
	return true
}

func (e *Engine) resend(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	if !isAdmin(uid(c)) {
		fail(c, 403, "仅管理员可补发")
		return
	}
	if c.ShouldBindJSON(&req) != nil || req.ID == "" {
		fail(c, 400, "请选择失败的企微回复")
		return
	}
	var t models.AssistantTask
	found, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND uid=? AND channel=? AND reply_state=? AND reply_pending=?", req.ID, uid(c), "wecom", "failed", false).Get(&t)
	var route map[string]string
	conf, configErr := e.loadConfig()
	if err != nil || !found || configErr != nil || !conf.wecomSocket() || json.Unmarshal([]byte(t.Auth), &route) != nil || route["tenant"] != wecomTenant(conf, conf.WecomBotID) || time.Since(time.UnixMilli(t.Created)) >= 24*time.Hour {
		fail(c, 400, "这条消息已过期、已处理或不属于当前机器人")
		return
	}
	if content, done, err := e.wecomStream(&t); err != nil || !done || content == inactiveBinding {
		fail(c, 400, "还没有可以补发的结果")
		return
	}
	count, err := e.db().NewSession(core.NewNullContext()).Where("id=? AND reply_state=?", t.Id, "failed").Cols("reply_state", "reply_pending", "reply_attempts", "next_reply", "reply_error").Update(&models.AssistantTask{ReplyState: "push", ReplyPending: true})
	if err != nil || count != 1 {
		fail(c, 409, "补发状态已更新，请刷新记录")
		return
	}
	ok(c, true)
}
