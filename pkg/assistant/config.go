// Package assistant connects authenticated conversations to a fixed catalogue of application actions.
package assistant

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

type Config struct {
	Enabled           bool   `json:"enabled"`
	BaseURL           string `json:"baseUrl"`
	APIKey            string `json:"apiKey"`
	Model             string `json:"model"`
	Timeout           int    `json:"timeout"`
	MaxSteps          int    `json:"maxSteps"`
	DailyLimit        int    `json:"dailyLimit"`
	AutoCreate        bool   `json:"autoCreate"`
	AdminDirectWrite  bool   `json:"adminDirectWrite"`
	VisionModel       string `json:"visionModel"`
	AllowPrivateURL   bool   `json:"allowPrivateUrl"`
	FeishuEnabled     bool   `json:"feishuEnabled"`
	FeishuAppID       string `json:"feishuAppId"`
	FeishuAppSecret   string `json:"feishuAppSecret"`
	FeishuVerifyToken string `json:"feishuVerifyToken"`
	FeishuEncryptKey  string `json:"feishuEncryptKey"`
	WecomEnabled      bool   `json:"wecomEnabled"`
	WecomMode         string `json:"wecomMode"`
	WecomBotID        string `json:"wecomBotId"`
	WecomBotSecret    string `json:"wecomBotSecret"`
	WecomToken        string `json:"wecomToken"`
	WecomAESKey       string `json:"wecomAesKey"`
}

func defaults() Config {
	return Config{Timeout: 45, MaxSteps: 12, DailyLimit: 100, WecomMode: "websocket", AdminDirectWrite: os.Getenv("EBK_ASSISTANT_ADMIN_DIRECT_WRITE") == "true"}
}

func (c Config) wecomSocket() bool { return c.WecomEnabled && c.WecomMode == "websocket" }

func isAdmin(uid int64) bool {
	for _, value := range strings.Split(os.Getenv("EBK_ASSISTANT_ADMIN_UIDS"), ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err == nil && uid > 0 && id == uid {
			return true
		}
	}
	return false
}

func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (e *Engine) seal(value string) (string, error) {
	key := sha256.Sum256([]byte("ezbookkeeping-assistant-v1:" + e.config.SecretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(value), []byte("assistant-v1"))), nil
}

func (e *Engine) open(value string) (string, error) {
	key := sha256.Sum256([]byte("ezbookkeeping-assistant-v1:" + e.config.SecretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(data) < gcm.NonceSize() {
		return "", errors.New("invalid encrypted configuration")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte("assistant-v1"))
	return string(plain), err
}

func (e *Engine) loadConfig() (Config, error) {
	conf := defaults()
	var row models.AssistantSettings
	found, err := e.db().NewSession(core.NewNullContext()).ID(1).Get(&row)
	if err != nil || !found {
		return conf, err
	}
	plain, err := e.open(row.Encrypted)
	if err != nil {
		return conf, err
	}
	// Existing installations keep their callback mode until the administrator switches it.
	conf.WecomMode = "callback"
	err = json.Unmarshal([]byte(plain), &conf)
	// Legacy application credentials cannot authenticate a smart bot. Require reconfiguration.
	var legacy struct {
		CorpID string `json:"wecomCorpId"`
	}
	if json.Unmarshal([]byte(plain), &legacy) == nil && legacy.CorpID != "" {
		conf.WecomEnabled = false
	}
	return conf, err
}

func validateConfig(c Config) error {
	if len(c.VisionModel) > 200 {
		return errors.New("视觉模型名称过长")
	}
	if c.Timeout < 5 || c.Timeout > 90 || c.MaxSteps < 1 || c.MaxSteps > 24 || c.DailyLimit < 1 || c.DailyLimit > 10000 {
		return errors.New("请求超时须为 5–90 秒，工具步数 1–24，每日任务数 1–10000")
	}
	if c.Enabled || c.BaseURL != "" {
		u, err := url.Parse(c.BaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(c.AllowPrivateURL && u.Scheme == "http")) {
			return errors.New("模型地址须为 HTTPS Base URL；本地 HTTP 需显式允许私有地址")
		}
		if strings.TrimSpace(c.Model) == "" || len(c.Model) > 200 {
			return errors.New("请填写模型名称")
		}
	}
	if c.FeishuEnabled && (c.FeishuAppID == "" || c.FeishuAppSecret == "" || c.FeishuVerifyToken == "" || c.FeishuEncryptKey == "") {
		return errors.New("请填写完整飞书凭据及 Encrypt Key")
	}
	if c.WecomMode != "" && c.WecomMode != "callback" && c.WecomMode != "websocket" {
		return errors.New("请选择企微长连接或 URL 回调模式")
	}
	if c.wecomSocket() {
		if strings.TrimSpace(c.WecomBotID) == "" || len(c.WecomBotID) > 80 || strings.TrimSpace(c.WecomBotSecret) == "" || len(c.WecomBotSecret) > 512 {
			return errors.New("请填写长连接专用的 BotID 和 Secret")
		}
	} else if c.WecomEnabled {
		key, err := base64.StdEncoding.DecodeString(c.WecomAESKey + "=")
		if err != nil || len(key) != 32 || len(c.WecomAESKey) != 43 || strings.TrimSpace(c.WecomToken) == "" || len(c.WecomToken) > 256 {
			return errors.New("请填写智能机器人 API 模式的 Token 及 43 位 EncodingAESKey")
		}
	}
	return nil
}

func modelClient(c Config) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if !c.AllowPrivateURL {
		transport.Proxy = nil
		transport.DialContext = publicDial
	}
	return &http.Client{Timeout: time.Duration(c.Timeout) * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are disabled") }}
}

func readJSONResponse(resp *http.Response, target any) error {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("远端服务返回 HTTP " + strconv.Itoa(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil {
		return err
	}
	if len(body) > 4<<20 {
		return errors.New("远端响应过大")
	}
	return json.Unmarshal(body, target)
}

func privateIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	for _, cidr := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		_, block, _ := net.ParseCIDR(cidr)
		if block.Contains(ip) {
			return true
		}
	}
	return false
}
