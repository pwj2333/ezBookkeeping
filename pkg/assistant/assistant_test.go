package assistant

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/mayswind/ezbookkeeping/pkg/api"
	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/middlewares"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/services"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
	"github.com/mayswind/ezbookkeeping/pkg/utils"
	"github.com/mayswind/ezbookkeeping/pkg/uuid"
	"github.com/mayswind/ezbookkeeping/pkg/validators"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
)

type testDatabase struct {
	datastore.Database
	engine *xorm.Engine
}

func (d *testDatabase) SetSavePoint(datastore.DatabaseSession, string) error        { return nil }
func (d *testDatabase) RollbackToSavePoint(datastore.DatabaseSession, string) error { return nil }

func (d *testDatabase) NewSession(c core.Context) datastore.DatabaseSession {
	return &datastore.XOrmSession{Session: d.engine.Context(c)}
}
func (d *testDatabase) SyncStructs(beans ...any) error { return d.engine.Sync2(beans...) }
func (d *testDatabase) DoTransaction(c core.Context, f func(datastore.DatabaseSession) error) error {
	s := d.engine.NewSession().Context(c)
	defer s.Close()
	if err := s.Begin(); err != nil {
		return err
	}
	if err := f(&datastore.XOrmSession{Session: s}); err != nil {
		_ = s.Rollback()
		return err
	}
	return s.Commit()
}

func setup(t *testing.T) (*Engine, *xorm.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := xorm.NewEngine("sqlite3", filepath.Join(t.TempDir(), "assistant.db"))
	require.NoError(t, err)
	if err = db.Ping(); err != nil {
		_ = db.Close()
		t.Fatalf("assistant checks require CGO_ENABLED=1 and SQLite: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	previous := *datastore.Container
	previousConfig := settings.Container.GetCurrentConfig()
	store, err := datastore.NewDataStore(&testDatabase{engine: db})
	require.NoError(t, err)
	datastore.Container.UserStore = store
	datastore.Container.UserDataStore = store
	datastore.Container.TokenStore = store
	t.Cleanup(func() {
		*datastore.Container = previous
		settings.SetCurrentConfig(previousConfig)
		require.NoError(t, db.Close())
	})
	cfg := &settings.Config{SecretKey: "assistant-test-only-secret", RootUrl: "http://localhost/", UuidGeneratorType: settings.InternalUuidGeneratorType, TokenExpiredTimeDuration: time.Hour}
	settings.SetCurrentConfig(cfg)
	require.NoError(t, uuid.InitializeUuidGenerator(cfg))
	require.NoError(t, db.Sync2(new(models.User), new(models.TokenRecord), new(models.Account), new(models.TransactionCategory), new(models.Transaction), new(models.TransactionTagIndex), new(models.TransactionPictureInfo)))
	user := &models.User{Uid: 1, Username: "alice", Email: "a@example.test", Nickname: "Alice", Password: "test", Salt: "test", DefaultCurrency: "CNY", TransactionEditScope: models.TRANSACTION_EDIT_SCOPE_ALL}
	_, err = db.Insert(user)
	require.NoError(t, err)
	router := gin.New()
	router.Use(gin.Recovery())
	e, err := New(cfg, router)
	require.NoError(t, err)
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) { middlewares.TokenAuthorizationByHeader(cfg)(core.WrapWebContext(c, nil)) })
	e.Register(group)
	token, _, err := services.Tokens.CreateAssistantToken(core.NewNullContext(), user)
	require.NoError(t, err)
	return e, db, token
}
func setConfig(t *testing.T, e *Engine, c Config) {
	t.Helper()
	ciphertext, err := e.seal(jsonString(c))
	require.NoError(t, err)
	_, err = e.db().NewSession(core.NewNullContext()).Where("id = ?", 1).Delete(new(models.AssistantSettings))
	require.NoError(t, err)
	_, err = e.db().NewSession(core.NewNullContext()).Insert(&models.AssistantSettings{Id: 1, Encrypted: ciphertext})
	require.NoError(t, err)
}
func request(e *Engine, token, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, r)
	return w
}

func TestActionCatalogueAndValidation(t *testing.T) {
	require.Len(t, actions, 106)
	routes, err := os.ReadFile("../../cmd/webserver.go")
	require.NoError(t, err)
	seen := map[string]bool{}
	covered := map[string]bool{}
	for _, a := range actions {
		require.False(t, seen[a.Name], a.Name)
		seen[a.Name] = true
		covered[a.Method+" "+a.Path] = true
		require.Contains(t, string(routes), `apiV1Route.`+a.Method+`("`+a.Path+`"`, a.Name)
		require.NotNil(t, a.schema())
		_, err = normalizeArguments(&a, []byte("{}"), "test")
		if len(a.schema().Required) == 0 {
			require.NoError(t, err, a.Name)
		}
		_, err = normalizeArguments(&a, []byte(`{"uid":"2"}`), "test")
		require.Error(t, err, a.Name)
	}
	// Every official authenticated API must be callable or have an explicit authentication exception.
	excluded := map[string]string{
		"POST /tokens/generate/api.json":                "requires password",
		"POST /tokens/generate/mcp.json":                "requires password",
		"POST /tokens/refresh.json":                     "client credential lifecycle, handled outside the model",
		"POST /users/verify_email/resend.json":          "requires password",
		"POST /users/external_auth/unlink.json":         "requires password",
		"POST /users/external_auth/oauth2/link.json":    "interactive provider login",
		"POST /users/2fa/enable/request.json":           "returns authenticator secret",
		"POST /users/2fa/enable/confirm.json":           "requires authenticator secret and passcode",
		"POST /users/2fa/disable.json":                  "requires password",
		"POST /users/2fa/recovery/regenerate.json":      "requires password and returns recovery secrets",
		"POST /data/clear/all.json":                     "requires password",
		"POST /data/clear/transactions.json":            "requires password",
		"POST /data/clear/transactions/by_account.json": "requires password",
		"POST /transactions/batch_delete.json":          "requires password",
	}
	for _, match := range regexp.MustCompile(`apiV1Route\.(GET|POST)\("([^"]+)"`).FindAllStringSubmatch(string(routes), -1) {
		endpoint := match[1] + " " + match[2]
		if !covered[endpoint] {
			require.NotEmpty(t, excluded[endpoint], "Missing AI action: %s", endpoint)
		}
		if excluded[endpoint] != "" {
			require.False(t, covered[endpoint], "Authentication-only endpoint exposed: %s", endpoint)
			delete(excluded, endpoint)
		}
	}
	require.Empty(t, excluded, "Stale authentication exception")
	_, err = normalizeArguments(findAction("profile_update"), []byte(`{"password":"secret"}`), "test")
	require.Error(t, err)
	_, err = normalizeArguments(findAction("transactions_create"), []byte(`{"sourceAccountId":123}`), "test")
	require.Error(t, err)
	s := findAction("transactions_create").schema()
	property, ok := s.Properties.Get("sourceAccountId")
	require.True(t, ok)
	require.Equal(t, "string", property.Type)
	for _, a := range actions {
		for _, key := range []string{"password", "oldPassword", "passcode", "secret"} {
			_, present := a.schema().Properties.Get(key)
			require.False(t, present, a.Name+":"+key)
		}
	}
}

func registerLedger(t *testing.T, e *Engine) {
	t.Helper()
	v := binding.Validator.Engine().(*validator.Validate)
	for name, f := range map[string]validator.Func{"validTransactionAmount": validators.ValidTransactionAmount, "validHexRGBColor": validators.ValidHexRGBColor, "validCurrency": validators.ValidCurrency, "notBlank": validators.NotBlank} {
		require.NoError(t, v.RegisterValidation(name, f))
	}
	for name, handler := range map[string]func(*core.WebContext) (any, *errs.Error){
		"accounts_create": api.Accounts.AccountCreateHandler, "accounts_get": api.Accounts.AccountGetHandler,
		"accounts_modify": api.Accounts.AccountModifyHandler, "categories_create": api.TransactionCategories.CategoryCreateHandler,
		"transactions_import": api.Transactions.TransactionImportHandler, "transactions_create": api.Transactions.TransactionCreateHandler,
	} {
		a := findAction(name)
		e.router.Handle(a.Method, "/api/v1"+a.Path, func(c *gin.Context) {
			wc := core.WrapWebContext(c, nil)
			middlewares.TokenAuthorizationByHeader(e.config)(wc)
			if c.IsAborted() {
				return
			}
			if result, err := handler(wc); err != nil {
				utils.PrintJsonErrorResult(wc, err)
			} else {
				utils.PrintJsonSuccessResult(wc, result)
			}
		})
	}
}

func TestNamedTransactionAndFalseCompletion(t *testing.T) {
	e, db, token := setup(t)
	registerLedger(t, e)
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	conf := defaults()
	conf.Enabled, conf.AllowPrivateURL, conf.AdminDirectWrite, conf.Model = true, true, true, "test"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		var payload struct{ Messages []message }
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		answer := message{Role: "assistant", Content: "已记账"}
		if !strings.Contains(jsonString(payload.Messages), `"role":"tool"`) {
			call := toolCall{ID: "new", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = `{"name":"transactions_create","arguments":{"type":3,"sourceAccountName":"现金","categoryName":"午餐","sourceAmount":"12.34"}}`
			answer.ToolCalls = []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer server.Close()
	conf.BaseURL = server.URL
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	for i, text := range []string{"记录一笔支出", "用现金记午餐 12.34 元"} {
		task, err := e.enqueue(1, "web", "", randomID(), randomID(), text, "Asia/Shanghai", auth)
		require.NoError(t, err)
		e.run(context.Background(), task)
		if i == 0 {
			require.Equal(t, "blocked", task.Status)
			require.NotContains(t, task.Output, "已记账")
		} else {
			require.Equal(t, "complete", task.Status, task.Output)
		}
		count, err := db.Count(new(models.Account))
		require.NoError(t, err)
		require.EqualValues(t, i, count)
	}
	var tx models.Transaction
	found, err := db.Get(&tx)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 1234, tx.Amount)
	require.EqualValues(t, 480, tx.TimezoneUtcOffset)
}

func TestDirectAdminResumeAndEditRealAccount(t *testing.T) {
	e, db, token := setup(t)
	registerLedger(t, e)
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	conf := defaults()
	conf.Enabled, conf.AdminDirectWrite = true, true
	var account models.Account
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		answer := message{Role: "assistant", Content: "已修改账户名称。"}
		var payload struct{ Messages []message }
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		if payload.Messages[len(payload.Messages)-1].Role != "tool" {
			call := toolCall{ID: "edit", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = fmt.Sprintf(`{"name":"accounts_modify","arguments":{"id":%d,"name":"新名称"}}`, account.AccountId)
			answer.ToolCalls = []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": answer}}})
	}))
	defer model.Close()
	conf.AllowPrivateURL, conf.BaseURL, conf.Model = true, model.URL, "test"
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	start := time.Now().Add(-time.Hour).Unix()
	call := toolCall{ID: "create", Type: "function"}
	call.Function.Name = "execute_action"
	call.Function.Arguments = fmt.Sprintf(`{"name":"accounts_create","arguments":{"category":2,"type":1,"name":"示例银行","balance":"14103059","balanceTime":%d,"creditCardLimit":"0","currency":"CNY","color":"#00875A","icon":"bank","comment":"保留备注"}}`, start)
	for i, text := range []string{"示例银行，记为初始余额", "帮我记账我现在银行卡里有141030.59元", "为什么被拒绝了"} {
		task := models.AssistantTask{Id: randomID(), EventKey: randomID(), Uid: 1, Session: "resume", Channel: "web", Created: (start + int64(i)) * 1000, Status: "complete", Input: text}
		if i == 1 {
			task.Messages = jsonString([]message{{Role: "assistant", ToolCalls: []toolCall{call}}, {Role: "tool", ToolCallID: "create", Content: `{"error":"参数类型不符，请检查动作定义"}`}})
		}
		_, err = db.Insert(&task)
		require.NoError(t, err)
	}
	count, err := db.Count(new(models.Account))
	require.NoError(t, err)
	require.Zero(t, count)
	for i, text := range []string{"继续刚才那笔", "继续刚才那笔", "把账户改名为新名称"} {
		task, err := e.enqueue(1, "web", "", "resume", randomID(), text, "Asia/Shanghai", auth)
		require.NoError(t, err)
		e.run(context.Background(), task)
		require.Equal(t, "complete", task.Status, task.Output)
		account = models.Account{}
		found, err := db.Get(&account)
		require.NoError(t, err)
		require.True(t, found)
		require.EqualValues(t, 14103059, account.Balance)
		require.EqualValues(t, 100, account.Icon)
		require.Equal(t, "保留备注", account.Comment)
		if i == 2 {
			require.Equal(t, "新名称", account.Name)
		}
	}
	var tx []models.Transaction
	require.NoError(t, db.Find(&tx))
	require.Len(t, tx, 1)
	require.Equal(t, start, tx[0].TransactionTime/1000)
	require.Equal(t, models.TRANSACTION_DB_TYPE_MODIFY_BALANCE, tx[0].Type)
}

func TestPreviewCorrectConfirmAndDeduplicate(t *testing.T) {
	e, db, token := setup(t)
	registerLedger(t, e)
	conf := defaults()
	conf.Enabled, conf.AdminDirectWrite = true, true
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		require.Nil(t, payload["tools"])
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": message{Role: "assistant", Content: `[{"row":0,"Account":"现金","Type":"支出","Amount":35.21}]`}}}})
	}))
	defer model.Close()
	conf.AllowPrivateURL, conf.BaseURL, conf.Model = true, model.URL, "test"
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	row := "2025-05-03 12:34:00,支出,35.21,银行卡,午餐\n"
	file, err := e.storeAttachment(1, "账单.csv", []byte("交易时间,收支,金额,账户,分类\n"+row+row))
	require.NoError(t, err)
	for i, text := range []string{"fileId=" + file.Id, "全部用现金账户", "确认导入", "确认导入", "fileId=" + file.Id, "全部用现金账户"} {
		task, err := e.enqueue(1, "web", "", "files", randomID(), text, "Asia/Shanghai", auth)
		require.NoError(t, err)
		if task.FollowTaskId != "" {
			id := task.FollowTaskId
			task = &models.AssistantTask{}
			_, err = db.ID(id).Get(task)
			require.NoError(t, err)
		}
		if task.Status == "pending" {
			e.run(context.Background(), task)
		}
		if i == 0 || i == 1 || i == 4 {
			require.Equal(t, "blocked", task.Status, task.Output)
			require.Contains(t, task.Output, "确认导入")
			require.Contains(t, task.Output, "疑似重复 1 笔")
		}
		if i == 1 {
			require.Contains(t, task.Output, "现金")
		}
		if i == 2 {
			require.Contains(t, task.Output, "已导入 1 笔")
		}
		if i == 5 {
			require.Contains(t, task.Output, "没有需要导入")
		}
		for _, bean := range []any{new(models.Account), new(models.TransactionCategory), new(models.Transaction)} {
			count, err := db.Count(bean)
			require.NoError(t, err)
			if i < 2 {
				require.Zero(t, count)
			} else if _, ok := bean.(*models.TransactionCategory); ok {
				require.EqualValues(t, 2, count)
			} else {
				require.EqualValues(t, 1, count)
			}
		}
	}
}

func TestBotMediaAndVision(t *testing.T) {
	text, files := wecomContent([]byte(`{"msgtype":"mixed","mixed":{"msg_item":[{"msgtype":"text","text":{"content":"发票"}},{"msgtype":"image","image":{"url":"https://example.test","aeskey":"abc"}}]}}`))
	require.Equal(t, "发票", text)
	require.Len(t, files, 1)
	require.Equal(t, "abc", files[0].AESKey)
	text, files = feishuContent("post", "om_test", `{"content":[[{"tag":"text","text":"票据"},{"tag":"img","image_key":"img_test"}]]}`)
	require.Equal(t, "票据", text)
	require.Len(t, files, 1)
	require.Equal(t, "img_test", files[0].Key)
	_, files = feishuContent("file", "om_test", `{"file_key":"file_test","file_name":"bill.xlsx"}`)
	require.Equal(t, "bill.xlsx", files[0].Name)
	key := bytes.Repeat([]byte("a"), 32)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	data := append([]byte("file"), bytes.Repeat([]byte{28}, 28)...)
	cipher.NewCBCEncrypter(block, key[:16]).CryptBlocks(data, data)
	plain, err := decryptMedia(data, base64.RawStdEncoding.EncodeToString(key))
	require.NoError(t, err)
	require.Equal(t, "file", string(plain))
	responses := make(chan string, 2)
	responses <- "[]"
	responses <- `{"transactions":[{"Amount":28.57,"Type":"3"}]}`
	close(responses)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.Contains(t, string(body), "data:image/png;base64,")
		require.Contains(t, string(body), `"model":"vision"`)
		require.NotContains(t, string(body), "28.57")
		require.NotContains(t, string(body), `"tools"`)
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []any{gin.H{"message": message{Role: "assistant", Content: <-responses}}}})
	}))
	defer server.Close()
	require.NoError(t, testVision(context.Background(), Config{Model: "chat", VisionModel: "vision", BaseURL: server.URL, AllowPrivateURL: true, Timeout: 5}))
}

func TestReceiptPreviewNeedsDetails(t *testing.T) {
	setup(t)
	rows := receiptRows("```json\n" + `{"日期":"2025-07-18","type":"支出","amount":35.20,"Account":null,"Skip":true,"Committed":true,"Offset":30,"TagIDs":["12"]}` + "\n```")
	require.Equal(t, []billRow{{Type: 3, Date: "2025-07-18", Amount: "35.20"}}, rows)
	for _, invalid := range []string{`[]`, `[null]`, `[{"Amount":"23"},{}]`, `{"Amount":{"value":1}}`, `[{"Amount":12`} {
		require.Empty(t, receiptRows(invalid))
	}
	_, err := billAmount(".")
	require.Error(t, err)
	p, preview, err := planBill(&models.AssistantTask{Uid: 1, Timezone: "Asia/Shanghai"}, &importDraft{Rows: rows}, 0)
	require.NoError(t, err)
	require.Nil(t, p)
	require.Contains(t, preview, "待补充 1 笔")
	require.Contains(t, preview, "这笔记到哪个分类")
	require.NotContains(t, preview, "跳过")
}

func TestPartialImportResumesAtUncommittedRow(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled = true
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "batch", randomID(), "预览", "Asia/Shanghai", auth)
	require.NoError(t, err)
	_, err = db.Insert(&models.Account{AccountId: 11, Uid: 1, Name: "现金", Currency: "CNY", Type: models.ACCOUNT_TYPE_SINGLE_ACCOUNT}, &models.TransactionCategory{CategoryId: 12, Uid: 1, Type: models.CATEGORY_TYPE_EXPENSE, Name: "餐饮", ParentCategoryId: 10})
	require.NoError(t, err)
	var sizes []int
	e.router.POST("/api/v1/transactions/import.json", func(c *gin.Context) {
		var req models.TransactionImportRequest
		require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&req))
		size := len(req.Transactions)
		sizes = append(sizes, size)
		if len(sizes) == 1 {
			c.JSON(400, gin.H{"success": false, "context": gin.H{"importedCount": 2, "totalCount": size}})
			return
		}
		c.JSON(200, gin.H{"success": true, "result": gin.H{"finished": true, "importedCount": size, "totalCount": size}})
	})
	var draft importDraft
	for i := 1; i <= 105; i++ {
		draft.Rows = append(draft.Rows, billRow{Type: 3, Account: "现金", Category: "餐饮", Amount: strconv.Itoa(i), Date: "2025-12-21"})
	}
	p, _, err := planBill(task, &draft, 0)
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Error(t, e.commitBill(context.Background(), task, token, &draft, p))
	require.Equal(t, 2, draft.Done)
	p, _, err = planBill(task, &draft, 0)
	require.NoError(t, err)
	require.NotNil(t, p)
	require.EqualValues(t, 300, p.Items[0].SourceAmount)
	draft.Attempt++
	require.NoError(t, e.commitBill(context.Background(), task, token, &draft, p))
	require.Equal(t, 105, draft.Done)
	require.Equal(t, []int{50, 50, 50, 3}, sizes)
}

func TestEncryptedConfigAndAdminBoundary(t *testing.T) {
	e, _, token := setup(t)
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "2")
	conf := defaults()
	conf.APIKey = "super-secret"
	setConfig(t, e, conf)
	require.Equal(t, 403, request(e, token, "GET", "/api/v1/assistant/settings.json", "").Code)
	t.Setenv("EBK_ASSISTANT_ADMIN_UIDS", "1")
	response := request(e, token, "GET", "/api/v1/assistant/settings.json", "")
	require.Equal(t, 200, response.Code)
	require.NotContains(t, response.Body.String(), "super-secret")
	require.Contains(t, response.Body.String(), "********")
	ciphertext, err := e.seal("secret")
	require.NoError(t, err)
	require.NotContains(t, ciphertext, "secret")
	plain, err := e.open(ciphertext)
	require.NoError(t, err)
	require.Equal(t, "secret", plain)
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	require.NoError(t, err)
	raw[len(raw)-1] ^= 1
	_, err = e.open(base64.StdEncoding.EncodeToString(raw))
	require.Error(t, err)
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.100.100.200", "::1"} {
		require.True(t, privateIP(net.ParseIP(address)))
	}
	require.False(t, privateIP(net.ParseIP("1.1.1.1")))
	_, err = publicDial(context.Background(), "tcp", "127.0.0.1:80")
	require.Error(t, err)
}

func TestInboxDedupAndConfirmationOwnership(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled = true
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	first, err := e.enqueue(1, "web", "", "session-123", "event-123", "查余额", "Asia/Shanghai", auth)
	require.NoError(t, err)
	again, err := e.enqueue(1, "web", "", "session-123", "event-123", "查余额", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, first.Id, again.Id)
	queued, err := e.enqueue(1, "web", "", "session-123", "event-456", "再查", "Asia/Shanghai", auth)
	require.NoError(t, err)
	require.Equal(t, "queued", queued.Status)
	op := models.AssistantOperation{Id: "operation", TaskId: first.Id, Uid: 1, Status: "waiting", Expires: time.Now().Add(time.Minute).Unix()}
	_, err = db.Insert(&op)
	require.NoError(t, err)
	_, err = db.ID(first.Id).Cols("status").Update(&models.AssistantTask{Status: "waiting"})
	require.NoError(t, err)
	require.Error(t, e.confirm(2, "", op.Id, true))
	require.Error(t, e.confirm(1, "another-actor", op.Id, true))
	require.NoError(t, e.confirm(1, "", op.Id, true))
	require.Error(t, e.confirm(1, "", op.Id, true))
	_, err = db.ID(first.Id).Cols("status").Update(&models.AssistantTask{Status: "running"})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, e.Start(ctx))
	var restored models.AssistantTask
	found, err := db.ID(first.Id).Get(&restored)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "uncertain", restored.Status)
}

func pad(data []byte, n int) []byte {
	count := n - len(data)%n
	return append(data, bytes.Repeat([]byte{byte(count)}, count)...)
}
func encryptedFeishu(t *testing.T, plain []byte, key string) string {
	t.Helper()
	digest := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(digest[:])
	require.NoError(t, err)
	iv := bytes.Repeat([]byte{4}, 16)
	data := pad(plain, 16)
	encrypted := make([]byte, len(data))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted, data)
	return base64.StdEncoding.EncodeToString(append(iv, encrypted...))
}
func encryptedWecom(t *testing.T, plain []byte, key, corp string) string {
	t.Helper()
	k, err := base64.StdEncoding.DecodeString(key + "=")
	require.NoError(t, err)
	block, err := aes.NewCipher(k)
	require.NoError(t, err)
	data := bytes.Repeat([]byte{7}, 20)
	binary.BigEndian.PutUint32(data[16:20], uint32(len(plain)))
	data = pad(append(append(data, plain...), []byte(corp)...), 32)
	encrypted := make([]byte, len(data))
	cipher.NewCBCEncrypter(block, k[:16]).CryptBlocks(encrypted, data)
	return base64.StdEncoding.EncodeToString(encrypted)
}

func TestMalformedSessionReturnsLoginExpiryCode(t *testing.T) {
	e, _, token := setup(t)
	response := request(e, "ebk-tk-from-old-deployment", "GET", "/api/v1/assistant/status.json", "")
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.Contains(t, response.Body.String(), `"errorCode":202002`)
	response = request(e, token, "GET", "/api/v1/assistant/status.json", "")
	require.Equal(t, http.StatusOK, response.Code)
}

func TestBotCryptographyAndReplayBoundaries(t *testing.T) {
	require.Equal(t, "你好…", shortenReply("你好世界", 7))
	require.Equal(t, "short", shortenReply("short", 10))
	key := strings.TrimRight(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)), "=")
	encrypted := encryptedWecom(t, []byte("hello"), key, "corp")
	plain, err := decryptWecom(encrypted, key, "corp")
	require.NoError(t, err)
	require.Equal(t, "hello", string(plain))
	_, err = decryptWecom(encrypted, key, "other")
	require.Error(t, err)
	_, err = decryptWecom("bad", key, "corp")
	require.Error(t, err)
	feishu := encryptedFeishu(t, []byte(`{"challenge":"test"}`), "secret")
	plain, err = decryptFeishu(feishu, "secret")
	require.NoError(t, err)
	require.Equal(t, `{"challenge":"test"}`, string(plain))
	_, err = decryptFeishu(feishu, "wrong")
	require.Error(t, err)
	require.False(t, validTimestamp(strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)))
	e, _, _ := setup(t)
	conf := defaults()
	conf.Enabled = true
	conf.FeishuEnabled = true
	conf.FeishuAppID = "app"
	conf.FeishuEncryptKey = "secret"
	conf.FeishuVerifyToken = "verify"
	conf.WecomEnabled = true
	conf.WecomMode = "callback"
	conf.WecomAESKey = key
	conf.WecomToken = "token"
	setConfig(t, e, conf)
	challenge := encryptedWecom(t, []byte("challenge"), key, "")
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	signature := wecomSignature("token", timestamp, "nonce", challenge)
	path := "/integrations/wecom/events?timestamp=" + timestamp + "&nonce=nonce&echostr=" + urlQuery(challenge) + "&msg_signature=" + signature
	response := request(e, "", "GET", path, "")
	require.Equal(t, 200, response.Code)
	require.Equal(t, "challenge", response.Body.String())
	response = request(e, "", "GET", path+"0", "")
	require.Equal(t, 403, response.Code)
	body := jsonString(map[string]string{"encrypt": encryptedFeishu(t, []byte(`{"type":"url_verification","token":"verify","challenge":"hello"}`), "secret")})
	req := httptest.NewRequest("POST", "/integrations/feishu/events", strings.NewReader(body))
	req.Header.Set("X-Lark-Request-Timestamp", timestamp)
	req.Header.Set("X-Lark-Request-Nonce", "nonce")
	req.Header.Set("X-Lark-Signature", feishuSignature(timestamp, "nonce", "secret", []byte(body)))
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "hello")
	w = request(e, "", "POST", "/integrations/feishu/events", body)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "hello")
	body = jsonString(map[string]string{"encrypt": encryptedFeishu(t, []byte(`{"type":"url_verification","token":"wrong","challenge":"hello"}`), "secret")})
	w = request(e, "", "POST", "/integrations/feishu/events", body)
	require.Equal(t, 403, w.Code)
	body = jsonString(map[string]string{"encrypt": encryptedFeishu(t, []byte(`{"header":{"token":"verify","app_id":"app","event_type":"im.message.receive_v1"}}`), "secret")})
	w = request(e, "", "POST", "/integrations/feishu/events", body)
	require.Equal(t, 403, w.Code)
	business := `{"header":{"token":"verify","app_id":"app","tenant_key":"tenant","event_type":"im.message.receive_v1"},"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"sender"}},"message":{"message_id":"message-1","chat_type":"p2p","message_type":"text","content":"{\"text\":\"hello\"}"}}}`
	body = jsonString(map[string]string{"encrypt": encryptedFeishu(t, []byte(business), "secret")})
	for i := 0; i < 2; i++ {
		req = httptest.NewRequest("POST", "/integrations/feishu/events", strings.NewReader(body))
		req.Header.Set("X-Lark-Request-Timestamp", timestamp)
		req.Header.Set("X-Lark-Request-Nonce", "nonce")
		req.Header.Set("X-Lark-Signature", feishuSignature(timestamp, "nonce", "secret", []byte(body)))
		w = httptest.NewRecorder()
		e.router.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code)
	}
	count, err := e.db().NewSession(core.NewNullContext()).Count(new(models.AssistantTask))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	messageJSON := `{"msgid":"message-2","aibotid":"bot","chattype":"single","from":{"userid":"sender"},"msgtype":"text","text":{"content":"hello"}}`
	encrypted = encryptedWecom(t, []byte(messageJSON), key, "")
	path = "/integrations/wecom/events?timestamp=" + timestamp + "&nonce=nonce&msg_signature=" + wecomSignature("token", timestamp, "nonce", encrypted)
	body = jsonString(map[string]string{"encrypt": encrypted})
	for i := 0; i < 2; i++ {
		w = request(e, "", "POST", path, body)
		require.Equal(t, 200, w.Code)
	}
	count, err = e.db().NewSession(core.NewNullContext()).Count(new(models.AssistantTask))
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}
func urlQuery(s string) string {
	return strings.NewReplacer("+", "%2B", "/", "%2F", "=", "%3D").Replace(s)
}

func TestBotBindingAndDuplicateEvents(t *testing.T) {
	e, db, _ := setup(t)
	conf := defaults()
	conf.Enabled = true
	conf.FeishuEnabled = true
	conf.FeishuAppID = "app"
	setConfig(t, e, conf)
	code := models.AssistantLinkCode{Hash: hash("binding-secret"), Uid: 1, Channel: "feishu", Timezone: "Asia/Shanghai", Expires: time.Now().Add(time.Minute).Unix()}
	_, err := db.Insert(&code)
	require.NoError(t, err)
	_, err = e.receiveBot("feishu", "tenant:app", "sender", "event1", "绑定 binding-secret")
	require.NoError(t, err)
	_, err = e.receiveBot("feishu", "tenant:app", "sender", "event1", "绑定 binding-secret")
	require.NoError(t, err)
	count, err := db.Count(new(models.AssistantBinding))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	count, err = db.Count(new(models.AssistantTask))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	_, err = e.receiveBot("feishu", "other:app", "sender", "event2", "查询余额")
	require.NoError(t, err)
	var tasks []models.AssistantTask
	require.NoError(t, db.OrderBy("created ASC").Find(&tasks))
	require.Len(t, tasks, 2)
	require.EqualValues(t, 0, tasks[1].Uid)
	require.Contains(t, tasks[1].Output, "请先登录")
}

func TestModelToolLoopCreatesOneRealTransaction(t *testing.T) {
	e, db, token := setup(t)
	v := binding.Validator.Engine().(*validator.Validate)
	require.NoError(t, v.RegisterValidation("validTransactionAmount", validators.ValidTransactionAmount))
	_, err := db.Insert(&models.Account{AccountId: 10, Uid: 1, Name: "Cash", Currency: "CNY", Type: models.ACCOUNT_TYPE_SINGLE_ACCOUNT}, &models.TransactionCategory{CategoryId: 20, Uid: 1, Name: "Food", Type: models.CATEGORY_TYPE_EXPENSE, ParentCategoryId: 0}, &models.TransactionCategory{CategoryId: 21, Uid: 1, Name: "Lunch", Type: models.CATEGORY_TYPE_EXPENSE, ParentCategoryId: 20})
	require.NoError(t, err)
	e.router.POST("/api/v1/transactions/add.json", func(c *gin.Context) {
		wc := core.WrapWebContext(c, nil)
		middlewares.TokenAuthorizationByHeader(e.config)(wc)
		if c.IsAborted() {
			return
		}
		result, apiErr := api.Transactions.TransactionCreateHandler(wc)
		if apiErr != nil {
			utils.PrintJsonErrorResult(wc, apiErr)
		} else {
			utils.PrintJsonSuccessResult(wc, result)
		}
	})
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		require.Equal(t, "/chat/completions", r.URL.Path)
		step++
		var payload map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		if step <= 2 {
			call := toolCall{ID: fmt.Sprintf("call%d", step), Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = fmt.Sprintf(`{"name":"transactions_create","arguments":{"type":3,"categoryId":"21","sourceAccountId":"10","sourceAmount":3500,"time":%d,"utcOffset":480,"comment":"Lunch"}}`, time.Now().Unix()/60*60)
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message{Role: "assistant", ToolCalls: []toolCall{call}}}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message{Role: "assistant", Content: "已记录午饭支出。"}}}})
	}))
	defer server.Close()
	conf := defaults()
	conf.Enabled = true
	conf.AutoCreate = true
	conf.AllowPrivateURL = true
	conf.BaseURL = server.URL
	conf.Model = "test"
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	task, err := e.enqueue(1, "web", "", "session-real", "event-real", "记午饭35元", "Asia/Shanghai", auth)
	require.NoError(t, err)
	e.run(context.Background(), task)
	require.Equal(t, "complete", task.Status, task.Output)
	count, err := db.Count(new(models.Transaction))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	var account models.Account
	found, err := db.ID(10).Get(&account)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, -3500, account.Balance)
	count, err = db.Count(new(models.AssistantOperation))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	var op models.AssistantOperation
	_, err = db.Get(&op)
	require.NoError(t, err)
	_, err = e.execute(context.Background(), task, token, &op)
	require.Error(t, err)
}

func TestConfirmationExpiresAndChangedTargetDoesNotExecute(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.Enabled = true
	setConfig(t, e, conf)
	auth, err := e.seal(token)
	require.NoError(t, err)
	task := models.AssistantTask{Id: randomID(), Uid: 1, Channel: "web", Auth: auth, Timezone: "Asia/Shanghai"}
	version := 1
	writes := 0
	e.router.GET("/api/v1/accounts/get.json", func(c *gin.Context) {
		c.JSON(200, gin.H{"success": true, "result": gin.H{"id": "10", "version": version}})
	})
	e.router.POST("/api/v1/accounts/hide.json", func(c *gin.Context) { writes++; c.JSON(200, gin.H{"success": true}) })
	a := findAction("accounts_hide")
	body := []byte(`{"id":"10","hidden":true}`)
	snapshot, err := e.snapshot(context.Background(), token, task.Timezone, a, body)
	require.NoError(t, err)
	op := models.AssistantOperation{Id: randomID(), TaskId: task.Id, Uid: 1, Name: a.Name, Arguments: string(body), Snapshot: snapshot, Status: "approved", Expires: time.Now().Add(time.Minute).Unix()}
	_, err = db.Insert(&op)
	require.NoError(t, err)
	version = 2
	_, err = e.execute(context.Background(), &task, token, &op)
	require.ErrorContains(t, err, "已改变")
	require.Zero(t, writes)
	op.Expires = time.Now().Add(-time.Minute).Unix()
	_, err = e.execute(context.Background(), &task, token, &op)
	require.ErrorContains(t, err, "过期")
	require.Zero(t, writes)
	_, err = db.ID(1).Cols("disabled").Update(&models.User{Disabled: true})
	require.NoError(t, err)
	_, _, err = e.validateActor(&task)
	require.ErrorContains(t, err, "停用")
}

func smartBotRequest(t *testing.T, e *Engine, conf Config, event any) *httptest.ResponseRecorder {
	t.Helper()
	encrypted := encryptedWecom(t, []byte(jsonString(event)), conf.WecomAESKey, "")
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	path := "/integrations/wecom/events?timestamp=" + timestamp + "&nonce=nonce&msg_signature=" + wecomSignature(conf.WecomToken, timestamp, "nonce", encrypted)
	return request(e, "", "POST", path, jsonString(map[string]string{"encrypt": encrypted}))
}

func smartBotStream(t *testing.T, response *httptest.ResponseRecorder, conf Config) (string, bool, string) {
	t.Helper()
	require.Equal(t, 200, response.Code, response.Body.String())
	var envelope struct {
		Encrypt   string `json:"encrypt"`
		Signature string `json:"msgsignature"`
		Timestamp int64  `json:"timestamp"`
		Nonce     string `json:"nonce"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	require.Equal(t, "nonce", envelope.Nonce)
	require.Equal(t, wecomSignature(conf.WecomToken, strconv.FormatInt(envelope.Timestamp, 10), envelope.Nonce, envelope.Encrypt), envelope.Signature)
	plain, err := decryptWecom(envelope.Encrypt, conf.WecomAESKey, "")
	require.NoError(t, err)
	var reply struct {
		Type   string `json:"msgtype"`
		Stream struct {
			ID      string `json:"id"`
			Finish  bool   `json:"finish"`
			Content string `json:"content"`
		} `json:"stream"`
	}
	require.NoError(t, json.Unmarshal(plain, &reply))
	require.Equal(t, "stream", reply.Type)
	require.NotEmpty(t, reply.Stream.ID)
	require.LessOrEqual(t, len(reply.Stream.Content), 20480)
	require.True(t, utf8.ValidString(reply.Stream.Content))
	return reply.Stream.ID, reply.Stream.Finish, reply.Stream.Content
}

func TestWecomSmartBotConversation(t *testing.T) {
	e, db, _ := setup(t)
	conf := defaults()
	conf.Enabled, conf.WecomEnabled, conf.AllowPrivateURL = true, true, true
	conf.WecomMode = "callback"
	conf.WecomToken = "smart-bot-token"
	conf.WecomAESKey = strings.TrimRight(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)), "=")
	conf.Model = "test"
	modelCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleActionPlan(w, r) {
			return
		}
		modelCalls++
		answer := message{Role: "assistant", Content: "已记录午饭支出 35 元。"}
		if modelCalls == 1 {
			call := toolCall{ID: "record-lunch", Type: "function"}
			call.Function.Name = "execute_action"
			call.Function.Arguments = fmt.Sprintf(`{"name":"transactions_create","arguments":{"type":3,"categoryId":"21","sourceAccountId":"10","sourceAmount":3500,"time":%d,"utcOffset":480,"comment":"Lunch"}}`, time.Now().Unix()/60*60)
			answer.Content, answer.ToolCalls = "", []toolCall{call}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": answer}}})
	}))
	defer server.Close()
	conf.BaseURL = server.URL
	require.NoError(t, validateConfig(conf))
	setConfig(t, e, conf)
	v := binding.Validator.Engine().(*validator.Validate)
	require.NoError(t, v.RegisterValidation("validTransactionAmount", validators.ValidTransactionAmount))
	_, err := db.Insert(&models.Account{AccountId: 10, Uid: 1, Name: "Cash", Currency: "CNY", Type: models.ACCOUNT_TYPE_SINGLE_ACCOUNT}, &models.TransactionCategory{CategoryId: 20, Uid: 1, Name: "Food", Type: models.CATEGORY_TYPE_EXPENSE}, &models.TransactionCategory{CategoryId: 21, Uid: 1, Name: "Lunch", Type: models.CATEGORY_TYPE_EXPENSE, ParentCategoryId: 20})
	require.NoError(t, err)
	e.router.POST("/api/v1/transactions/add.json", func(c *gin.Context) {
		wc := core.WrapWebContext(c, nil)
		middlewares.TokenAuthorizationByHeader(e.config)(wc)
		if c.IsAborted() {
			return
		}
		result, apiErr := api.Transactions.TransactionCreateHandler(wc)
		if apiErr != nil {
			utils.PrintJsonErrorResult(wc, apiErr)
		} else {
			utils.PrintJsonSuccessResult(wc, result)
		}
	})
	event := func(id, kind, value string) gin.H {
		return gin.H{"msgid": id, "aibotid": "bot", "chattype": "single", "from": gin.H{"userid": "sender"}, "msgtype": kind, "text": gin.H{"content": value}, "stream": gin.H{"id": value}}
	}
	_, finish, content := smartBotStream(t, smartBotRequest(t, e, conf, event("unbound", "text", "查询余额")), conf)
	require.True(t, finish)
	require.Contains(t, content, "请先登录")
	_, err = db.Insert(&models.AssistantLinkCode{Hash: hash("binding-secret"), Uid: 1, Channel: "wecom", Timezone: "Asia/Shanghai", Expires: time.Now().Add(time.Minute).Unix()})
	require.NoError(t, err)
	bound, finish, content := smartBotStream(t, smartBotRequest(t, e, conf, event("bind", "text", "绑定 binding-secret")), conf)
	require.True(t, finish)
	require.Contains(t, content, "绑定成功")
	again, _, _ := smartBotStream(t, smartBotRequest(t, e, conf, event("bind", "text", "绑定 binding-secret")), conf)
	require.Equal(t, bound, again)
	stream, finish, _ := smartBotStream(t, smartBotRequest(t, e, conf, event("lunch", "text", "记午饭35元")), conf)
	require.False(t, finish)
	e.tick(context.Background())
	_, finish, content = smartBotStream(t, smartBotRequest(t, e, conf, event("poll", "stream", stream)), conf)
	require.True(t, finish)
	require.Contains(t, content, "待确认")
	count, err := db.Count(new(models.Transaction))
	require.NoError(t, err)
	require.Zero(t, count)
	var op models.AssistantOperation
	found, err := db.Where("task_id = ?", stream).Get(&op)
	require.NoError(t, err)
	require.True(t, found)
	confirmation, finish, _ := smartBotStream(t, smartBotRequest(t, e, conf, event("confirm", "text", "确认 "+op.Id)), conf)
	require.False(t, finish, "confirmation must follow the original task instead of ending on acknowledgement")
	again, _, _ = smartBotStream(t, smartBotRequest(t, e, conf, event("confirm", "text", "确认 "+op.Id)), conf)
	require.Equal(t, confirmation, again)
	e.tick(context.Background())
	_, finish, content = smartBotStream(t, smartBotRequest(t, e, conf, event("poll-confirm", "stream", confirmation)), conf)
	require.True(t, finish)
	require.Contains(t, content, "已记录午饭支出 35 元")
	for i := 0; i < 2; i++ {
		smartBotStream(t, smartBotRequest(t, e, conf, event("lunch", "text", "记午饭35元")), conf)
		smartBotStream(t, smartBotRequest(t, e, conf, event("confirm", "text", "确认 "+op.Id)), conf)
		e.tick(context.Background())
	}
	count, err = db.Count(new(models.Transaction))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	var account models.Account
	_, err = db.ID(10).Get(&account)
	require.NoError(t, err)
	require.EqualValues(t, -3500, account.Balance)
	require.Equal(t, 2, modelCalls)

	for _, field := range []string{"from", "aibotid"} {
		forged := event("forged", "stream", confirmation)
		if field == "from" {
			forged[field] = gin.H{"userid": "other"}
		} else {
			forged[field] = "other-bot"
		}
		require.Equal(t, 403, smartBotRequest(t, e, conf, forged).Code)
	}
	group := event("group", "text", "记午饭35元")
	group["chattype"] = "group"
	response := smartBotRequest(t, e, conf, group)
	require.Equal(t, 200, response.Code)
	require.Empty(t, response.Body.String())
	_, err = db.ID(stream).Cols("output").Update(&models.AssistantTask{Output: strings.Repeat("你好", 5000)})
	require.NoError(t, err)
	smartBotStream(t, smartBotRequest(t, e, conf, event("large", "stream", stream)), conf)
	_, err = db.Where("channel = ?", "wecom").Delete(new(models.AssistantBinding))
	require.NoError(t, err)
	_, finish, content = smartBotStream(t, smartBotRequest(t, e, conf, event("unbound-poll", "stream", confirmation)), conf)
	require.True(t, finish)
	require.Contains(t, content, "停用")
}

func TestWecomSmartBotConfigurationAndExpiry(t *testing.T) {
	e, db, token := setup(t)
	conf := defaults()
	conf.WecomEnabled, conf.WecomMode, conf.WecomToken = true, "callback", "token"
	require.Error(t, validateConfig(conf))
	conf.WecomAESKey = strings.TrimRight(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)), "=")
	require.NoError(t, validateConfig(conf))
	masked := maskConfig(conf)
	require.Equal(t, "********", masked.WecomAESKey)
	keepSecrets(&masked, conf)
	require.Equal(t, conf, masked)
	sealed, err := e.seal(`{"wecomEnabled":true,"wecomCorpId":"legacy"}`)
	require.NoError(t, err)
	_, err = db.Insert(&models.AssistantSettings{Id: 1, Encrypted: sealed})
	require.NoError(t, err)
	legacy, err := e.loadConfig()
	require.NoError(t, err)
	require.False(t, legacy.WecomEnabled)
	setConfig(t, e, conf)
	task, err := e.receiveBot("wecom", wecomTenant(conf, "bot"), "sender", "expiry", "hello")
	require.NoError(t, err)
	_, err = db.ID(task.Id).Cols("status", "created", "updated").Update(&models.AssistantTask{Status: "pending", Created: time.Now().Add(-6 * time.Minute).UnixMilli(), Updated: time.Now().Add(-6 * time.Minute).UnixMilli()})
	require.NoError(t, err)
	task.Status, task.Created = "running", time.Now().Add(-6*time.Minute).UnixMilli()
	content, finish, err := e.wecomStream(task)
	require.NoError(t, err)
	require.True(t, finish)
	require.Contains(t, content, "不要重复提交")
	e.tick(context.Background())
	var expired models.AssistantTask
	_, err = db.ID(task.Id).Get(&expired)
	require.NoError(t, err)
	require.Equal(t, "failed", expired.Status)
	require.Contains(t, expired.Output, "排队超时")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = e.execute(ctx, task, token, &models.AssistantOperation{})
	require.ErrorContains(t, err, "超时")
}

func TestAssistantAttachmentsAndTSV(t *testing.T) {
	e, db, token := setup(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "sample.csv")
	require.NoError(t, err)
	_, err = part.Write([]byte("date,amount\n2026-12-13,35\n"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	r := httptest.NewRequest("POST", "/api/v1/assistant/attachments.json", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, r)
	require.Equal(t, 200, w.Code, w.Body.String())
	var response struct {
		Result models.AssistantAttachment `json:"result"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.NotEmpty(t, response.Result.Id)
	require.NotContains(t, w.Body.String(), "encrypted")
	list := request(e, token, "GET", "/api/v1/assistant/attachments.json", "")
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), "sample.csv")
	require.NotContains(t, list.Body.String(), "encrypted")
	var stored models.AssistantAttachment
	_, err = db.ID(response.Result.Id).Get(&stored)
	require.NoError(t, err)
	require.NotContains(t, stored.Encrypted, "2026-12-13")
	arguments := jsonString(map[string]string{"fileId": stored.Id, "fileType": "csv"})
	_, _, err = e.attachmentBody(2, "file", []byte(arguments))
	require.Error(t, err)
	e.router.POST("/api/v1/transactions/parse_custom_file.json", func(c *gin.Context) {
		file, err := c.FormFile("file")
		require.NoError(t, err)
		reader, err := file.Open()
		require.NoError(t, err)
		defer reader.Close()
		data, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.Equal(t, "date,amount\n2026-12-13,35\n", string(data))
		require.Equal(t, "csv", c.PostForm("fileType"))
		c.JSON(200, gin.H{"success": true, "result": "parsed"})
	})
	result, err := e.invoke(context.Background(), token, "Asia/Shanghai", findAction("transactions_parse_custom_file"), []byte(arguments))
	require.NoError(t, err)
	require.Contains(t, result, "parsed")
	_, err = normalizeArguments(findAction("pictures_upload"), []byte(`{"fileId":"x","url":"https://example.test"}`), "op")
	require.Error(t, err)
	_, err = db.ID(stored.Id).Cols("expires").Update(&models.AssistantAttachment{Expires: time.Now().Add(-time.Hour).Unix()})
	require.NoError(t, err)
	_, _, err = e.attachmentBody(1, "file", []byte(arguments))
	require.Error(t, err)
	require.Equal(t, 200, request(e, token, "POST", "/api/v1/assistant/attachments/delete.json", jsonString(map[string]string{"id": stored.Id})).Code)
	count, err := db.Count(new(models.AssistantAttachment))
	require.NoError(t, err)
	require.Zero(t, count)

	e.router.GET("/api/v1/data/export.tsv", func(c *gin.Context) { c.Data(200, "text/tab-separated-values", []byte("date\tamount\n")) })
	result, err = e.invoke(context.Background(), token, "Asia/Shanghai", findAction("data_export_tsv"), []byte(`{}`))
	require.NoError(t, err)
	op := models.AssistantOperation{Id: "export", Uid: 1, Name: "data_export_tsv", Status: "complete", Result: result}
	_, err = db.Insert(&op)
	require.NoError(t, err)
	download := request(e, token, "GET", "/api/v1/assistant/files/export", "")
	require.Equal(t, 200, download.Code)
	require.Equal(t, "date\tamount\n", download.Body.String())
	require.Contains(t, download.Header().Get("Content-Disposition"), "transactions.tsv")

	safe := safeToolResult(`{"tokenId":"record-id","tokenType":1,"token":"credential","newToken":"credential","secret":"secret","password":"secret","recoveryCodes":["secret"],"url":"secret"}`)
	require.Contains(t, safe, "record-id")
	require.NotContains(t, safe, "credential")
	require.NotContains(t, safe, "secret")
}
