package assistant

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

type attachmentRequest struct {
	FileID          string `json:"fileId" binding:"required" jsonschema_description:"用户上传返回的附件ID，不得编造；禁止URL或本地路径"`
	ClientSessionID string `json:"clientSessionId,omitempty"`
}

// Flat fields match the existing multipart import API without accepting arbitrary form fields.
type importAttachmentRequest struct {
	FileID                    string `json:"fileId" binding:"required"`
	FileType                  string `json:"fileType" binding:"required"`
	FileEncoding              string `json:"fileEncoding,omitempty"`
	Options                   string `json:"options,omitempty"`
	AIPrompt                  string `json:"aiPrompt,omitempty"`
	ColumnMapping             string `json:"columnMapping,omitempty"`
	TransactionTypeMapping    string `json:"transactionTypeMapping,omitempty"`
	HasHeaderLine             bool   `json:"hasHeaderLine,omitempty"`
	TimeFormat                string `json:"timeFormat,omitempty"`
	TimezoneFormat            string `json:"timezoneFormat,omitempty"`
	AmountDecimalSeparator    string `json:"amountDecimalSeparator,omitempty"`
	AmountDigitGroupingSymbol string `json:"amountDigitGroupingSymbol,omitempty"`
	GeoSeparator              string `json:"geoSeparator,omitempty"`
	GeoOrder                  string `json:"geoOrder,omitempty"`
	TagSeparator              string `json:"tagSeparator,omitempty"`
}

func attachmentField(action string) string {
	switch action {
	case "profile_upload_avatar":
		return "avatar"
	case "transactions_parse_custom_file", "transactions_parse_import":
		return "file"
	case "pictures_upload":
		return "picture"
	case "recognize_receipt":
		return "image"
	case "custom_icons_upload":
		return "icon"
	}
	return ""
}

func (e *Engine) uploadAttachment(c *gin.Context) {
	file, err := c.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if err != nil || file.Size < 1 || file.Size > 5<<20 {
		fail(c, 400, "请选择 1 字节至 5 MiB 的附件")
		return
	}
	reader, err := file.Open()
	if err != nil {
		fail(c, 400, "附件无法读取")
		return
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, (5<<20)+1))
	if err != nil || len(body) > 5<<20 {
		fail(c, 400, "附件读取失败或超出大小限制")
		return
	}
	fileRow, err := e.storeAttachment(uid(c), file.Filename, body)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	ok(c, fileRow)
}

func (e *Engine) storeAttachment(userID int64, filename string, body []byte) (*models.AssistantAttachment, error) {
	if len(body) == 0 || len(body) > 5<<20 {
		return nil, errors.New("请选择 1 字节至 5 MiB 的附件")
	}
	name := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if name == "." || len(name) > 255 || strings.ContainsAny(name, "\r\n\x00") {
		return nil, errors.New("附件名称无效")
	}
	e.inboxMu.Lock()
	defer e.inboxMu.Unlock()
	// ponytail: at most three 5 MiB encrypted uploads per user. Expired uploads are
	// removed on the next upload; use object storage if larger files become necessary.
	_, err := e.db().NewSession(core.NewNullContext()).Where("expires < ?", time.Now().Unix()).Delete(new(models.AssistantAttachment))
	if err != nil {
		return nil, errors.New("清理过期附件失败")
	}
	count, err := e.db().NewSession(core.NewNullContext()).Where("uid = ?", userID).Count(new(models.AssistantAttachment))
	if err != nil {
		return nil, errors.New("读取附件失败")
	}
	if count >= 3 {
		return nil, errors.New("最多保留三个临时附件，请先删除不需要的附件")
	}
	sealed, err := e.seal(base64.StdEncoding.EncodeToString(body))
	if err != nil {
		return nil, errors.New("附件加密失败")
	}
	fileRow := models.AssistantAttachment{Id: randomID(), Uid: userID, Name: name, Encrypted: sealed, Expires: time.Now().Add(24 * time.Hour).Unix()}
	if _, err = e.db().NewSession(core.NewNullContext()).Insert(&fileRow); err != nil {
		return nil, errors.New("保存附件失败")
	}
	return &fileRow, nil
}

func (e *Engine) listAttachments(c *gin.Context) {
	var files []models.AssistantAttachment
	if err := e.db().NewSession(core.NewNullContext()).Where("uid = ? AND expires > ?", uid(c), time.Now().Unix()).Cols("id", "name", "expires").Find(&files); err != nil {
		fail(c, 500, "读取附件失败")
		return
	}
	ok(c, files)
}

func (e *Engine) deleteAttachment(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&req) != nil || req.ID == "" {
		fail(c, 400, "附件ID无效")
		return
	}
	if _, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ?", req.ID, uid(c)).Delete(new(models.AssistantAttachment)); err != nil {
		fail(c, 500, "删除附件失败")
		return
	}
	ok(c, true)
}

func (e *Engine) attachmentBody(userID int64, field string, args []byte) ([]byte, string, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(args, &values); err != nil {
		return nil, "", err
	}
	var fileID string
	if json.Unmarshal(values["fileId"], &fileID) != nil {
		return nil, "", errors.New("请先在网页 AI 助手上传附件并提供附件ID")
	}
	data, name, err := e.readAttachment(userID, fileID)
	if err != nil {
		return nil, "", err
	}
	return multipartBody(field, name, data, values)
}

func (e *Engine) readAttachment(userID int64, fileID string) ([]byte, string, error) {
	var file models.AssistantAttachment
	found, err := e.db().NewSession(core.NewNullContext()).Where("id = ? AND uid = ? AND expires > ?", fileID, userID, time.Now().Unix()).Get(&file)
	if err != nil || !found {
		return nil, "", errors.New("附件不存在、已过期或不属于当前用户")
	}
	sealed, err := e.open(file.Encrypted)
	if err != nil {
		return nil, "", err
	}
	data, err := base64.StdEncoding.DecodeString(sealed)
	return data, file.Name, err
}
func multipartBody(field, name string, data []byte, values map[string]json.RawMessage) ([]byte, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(field, name)
	if err != nil {
		return nil, "", err
	}
	if _, err = part.Write(data); err != nil {
		return nil, "", err
	}
	delete(values, "fileId")
	for key, raw := range values {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			value = string(raw)
		}
		if err = writer.WriteField(key, value); err != nil {
			return nil, "", err
		}
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}
