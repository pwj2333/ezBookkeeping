package assistant

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"golang.org/x/net/websocket"
)

type mediaRef struct {
	URL                              string `json:"url,omitempty"`
	AESKey                           string `json:"aeskey,omitempty"`
	Name, Message, Key, Kind, FileID string
}

func wecomContent(body []byte) (string, []mediaRef) {
	type item struct {
		Type        string `json:"msgtype"`
		Text, Voice struct{ Content string }
		Image, File mediaRef
	}
	var msg struct {
		item
		Mixed struct {
			Items []item `json:"msg_item"`
		}
	}
	if json.Unmarshal(body, &msg) != nil {
		return "[暂不支持]", nil
	}
	items := []item{msg.item}
	if msg.Type == "mixed" {
		items = msg.Mixed.Items
	}
	var parts []string
	var files []mediaRef
	for _, part := range items {
		switch part.Type {
		case "text":
			parts = append(parts, part.Text.Content)
		case "voice":
			if strings.TrimSpace(part.Voice.Content) == "" {
				return "[暂不支持]", nil
			}
			parts = append(parts, part.Voice.Content)
		case "image", "file":
			ref := part.Image
			if part.Type == "file" {
				ref = part.File
			}
			files = append(files, mediaRef{Kind: part.Type, URL: ref.URL, AESKey: ref.AESKey})
		default:
			return "[暂不支持]", nil
		}
	}
	return strings.Join(parts, "\n"), files
}

func feishuContent(kind, id, body string) (string, []mediaRef) {
	type item struct {
		Tag, Text string
		Image     string `json:"image_key"`
		File      string `json:"file_key"`
		Name      string `json:"file_name"`
	}
	var msg struct {
		item
		Title   string
		Content [][]item
	}
	if json.Unmarshal([]byte(body), &msg) != nil {
		return "[暂不支持]", nil
	}
	msg.Tag = kind
	rows := [][]item{{msg.item}}
	var parts []string
	if kind == "post" {
		rows = msg.Content
		parts = append(parts, msg.Title)
	}
	var files []mediaRef
	for _, row := range rows {
		for _, it := range row {
			switch it.Tag {
			case "text", "a":
				parts = append(parts, it.Text)
			case "img", "image":
				files = append(files, mediaRef{Message: id, Kind: "image", Key: it.Image})
			case "file":
				files = append(files, mediaRef{Message: id, Kind: "file", Key: it.File, Name: it.Name})
			default:
				return "[暂不支持]", nil
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), files
}

const feishuBase = "https://open.feishu.cn/open-apis/"

func feishuToken(ctx context.Context, c Config) (string, error) {
	var token struct {
		Code  int
		Token string `json:"tenant_access_token"`
	}
	err := platformRequest(ctx, "POST", feishuBase+"auth/v3/tenant_access_token/internal", map[string]string{"app_id": c.FeishuAppID, "app_secret": c.FeishuAppSecret}, "", &token)
	if err != nil || token.Code != 0 || token.Token == "" {
		return "", errors.New("飞书认证失败")
	}
	return token.Token, nil
}

var errDownload = errors.New("附件没有成功读取，请重新发送不超过 5 MiB 的图片或账单文件。")

func decryptMedia(data []byte, key string) ([]byte, error) {
	k, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(key, "="))
	if err != nil || len(k) != 32 || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errDownload
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, k[:aes.BlockSize]).CryptBlocks(data, data)
	return unpad(data, 32)
}

func downloadMedia(ctx context.Context, c Config, channel string, ref mediaRef) ([]byte, string, error) {
	address, token := ref.URL, ""
	if channel == "feishu" {
		for _, key := range []string{ref.Message, ref.Key} {
			if key == "" || len(key) > 256 || strings.ContainsAny(key, "/\\?#%.") {
				return nil, "", errDownload
			}
		}
		address = feishuBase + "im/v1/messages/" + url.PathEscape(ref.Message) + "/resources/" + url.PathEscape(ref.Key) + "?type=" + ref.Kind
		var err error
		token, err = feishuToken(ctx, c)
		if err != nil {
			return nil, "", errDownload
		}
	} else if channel != "wecom" || ref.AESKey == "" {
		return nil, "", errDownload
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.Hostname() == "" || req.URL.User != nil || (req.URL.Port() != "" && req.URL.Port() != "443") {
		return nil, "", errDownload
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := modelClient(Config{Timeout: 20}).Do(req)
	if err != nil {
		return nil, "", errDownload
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", errDownload
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (5<<20)+33))
	if err != nil || len(data) > (5<<20)+32 {
		return nil, "", errDownload
	}
	if channel == "wecom" {
		data, err = decryptMedia(data, ref.AESKey)
	}
	if err != nil || len(data) == 0 || len(data) > 5<<20 {
		return nil, "", errDownload
	}
	name := ref.Name
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && name == "" {
		name = params["filename"]
	}
	if name == "" {
		name = "账单.csv"
		if bytes.HasPrefix(data, []byte("PK")) {
			name = "账单.xlsx"
		}
	}
	if ref.Kind == "image" && !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return nil, "", errDownload
	}
	return data, name, nil
}

type exportFile struct {
	Name    string `json:"fileName"`
	Encoded string `json:"fileBase64"`
	ID      string
	Data    []byte
}

func (e *Engine) pendingExport(task *models.AssistantTask) (*exportFile, error) {
	if task.Uid == 0 {
		return nil, nil
	}
	id := task.Id
	if task.FollowTaskId != "" {
		id = task.FollowTaskId
	}
	var op models.AssistantOperation
	found, err := e.db().NewSession(core.NewNullContext()).Where("task_id = ? AND uid = ? AND name IN (?, ?) AND status = ? AND (delivered = ? OR delivered IS NULL)", id, task.Uid, "data_export", "data_export_tsv", "complete", false).OrderBy("created ASC").Get(&op)
	if err != nil || !found {
		return nil, err
	}
	var route map[string]string
	if json.Unmarshal([]byte(task.Auth), &route) != nil || hash(task.Channel+":"+route["tenant"]+":"+route["sender"]) != task.Actor {
		return nil, errors.New("无法核对收件人")
	}
	_, cleanup, err := e.validateActor(task)
	if err != nil {
		return nil, nil
	}
	cleanup()
	var file exportFile
	if json.Unmarshal([]byte(op.Result), &file) != nil || file.Encoded == "" {
		return nil, nil
	}
	file.ID = op.Id
	file.Data, err = base64.StdEncoding.DecodeString(file.Encoded)
	return &file, err
}
func (e *Engine) markDelivered(id string) error {
	_, err := e.db().NewSession(core.NewNullContext()).ID(id).Cols("delivered").Update(&models.AssistantOperation{Delivered: true})
	return err
}

func sendFeishuFile(ctx context.Context, token, sender string, file *exportFile) error {
	body, kind, err := multipartBody("file", file.Name, file.Data, map[string]json.RawMessage{"file_name": rawValue(file.Name), "file_type": rawValue("stream")})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", feishuBase+"im/v1/files", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := modelClient(Config{Timeout: 25}).Do(req)
	if err != nil {
		return err
	}
	var upload struct {
		Code int
		Data struct {
			Key string `json:"file_key"`
		}
	}
	if readJSONResponse(resp, &upload) != nil || upload.Code != 0 || upload.Data.Key == "" {
		return errors.New("发送附件失败")
	}
	var result struct{ Code int }
	err = platformRequest(ctx, "POST", feishuBase+"im/v1/messages?receive_id_type=open_id", map[string]string{"receive_id": sender, "msg_type": "file", "content": jsonString(map[string]string{"file_key": upload.Data.Key}), "uuid": file.ID}, token, &result)
	if err != nil || result.Code != 0 {
		return errors.New("发送附件失败")
	}
	return nil
}

// ponytail: one upload in flight per socket. Each acknowledgement advances one
// chunk, leaving the socket reader free for messages and heartbeats.
type wecomUpload struct {
	file                           *exportFile
	task                           models.AssistantTask
	request, uploadID, sender, cmd string
	index                          int
	sent                           time.Time
}

const chunkBytes = 512 << 10

func (u *wecomUpload) send(conn *websocket.Conn, cmd string, body any) error {
	u.request, u.cmd, u.sent = randomID(), cmd, time.Now()
	return sendWecomFrame(conn, cmd, u.request, body)
}
func (e *Engine) advanceUpload(conn *websocket.Conn, u *wecomUpload, frame wecomFrame) error {
	if u.file == nil || frame.Headers.RequestID != u.request {
		return nil
	}
	var body struct {
		UploadID string `json:"upload_id"`
		MediaID  string `json:"media_id"`
	}
	_ = json.Unmarshal(frame.Body, &body)
	if frame.ErrorCode == nil || *frame.ErrorCode != 0 {
		return errors.New("企微未接收附件")
	}
	switch u.cmd {
	case "aibot_upload_media_init":
		if body.UploadID == "" {
			return errors.New("未取得上传标识")
		}
		u.uploadID = body.UploadID
	case "aibot_upload_media_chunk":
		u.index++
	case "aibot_upload_media_finish":
		if body.MediaID == "" {
			return errors.New("未取得文件标识")
		}
		if _, cleanup, err := e.validateActor(&u.task); err != nil {
			return err
		} else {
			cleanup()
		}
		return u.send(conn, "aibot_send_msg", map[string]any{"chatid": u.sender, "chat_type": 1, "msgtype": "file", "file": map[string]string{"media_id": body.MediaID}})
	case "aibot_send_msg":
		if err := e.markDelivered(u.file.ID); err != nil {
			return err
		}
		*u = wecomUpload{}
		return nil
	}
	start := u.index * chunkBytes
	if start >= len(u.file.Data) {
		return u.send(conn, "aibot_upload_media_finish", map[string]string{"upload_id": u.uploadID})
	}
	return u.send(conn, "aibot_upload_media_chunk", map[string]any{"upload_id": u.uploadID, "chunk_index": u.index, "base64_data": u.file.Data[start:min(start+chunkBytes, len(u.file.Data))]})
}
