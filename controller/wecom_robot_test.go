package controller

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var wecomRobotActor = &model.User{Id: 1, Username: "wecom-root", Role: common.RoleRootUser}

const wecomRobotTestKey = "0123456789abcdef-WECOM_key"

func setupWecomRobotTest(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupThirdPartySiteTest(t)
	require.NoError(t, db.AutoMigrate(&model.WecomRobot{}, &model.ReceivableBillReminder{}, &model.AuditLog{}))
	clearTables := func() {
		for _, table := range []any{&model.WecomRobot{}, &model.AuditLog{}} {
			// A fresh session per table: GORM reuses the Statement of a stored session, so every Delete would hit the first table.
			require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
		}
	}
	clearTables()
	t.Cleanup(clearTables)
	return db
}

type wecomRobotResult[T any] struct {
	Success    bool   `json:"success"`
	MessageKey string `json:"message_key"`
	Field      string `json:"field"`
	Data       T      `json:"data"`
}

func wecomRobotCall[T any](t *testing.T, method, target, body string, params gin.Params, handler gin.HandlerFunc) (wecomRobotResult[T], string) {
	t.Helper()
	response := channelSupplierRequest(t, method, target, body, wecomRobotActor, params, handler)
	require.Equal(t, http.StatusOK, response.Code)
	var result wecomRobotResult[T]
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return result, response.Body.String()
}

func wecomRobotBody(name, webhook string, extra string) string {
	return `{"name":"` + name + `","webhook_url":"` + webhook + `"` + extra + `}`
}

func wecomRobotURL(key string) string { return model.WecomRobotWebhookURLPrefix + key }

func TestWecomRobotWebhookURLParsing(t *testing.T) {
	for _, tc := range []struct {
		raw, key string
		ok       bool
	}{
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-DEF_123", "abc-DEF_123", true},
		{"  https://QYAPI.weixin.qq.com/cgi-bin/webhook/send?key=abc\n", "abc", true},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?debug=1&key=abc&x=y", "abc", true},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc#frag", "abc", true},
		{"http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc", "", false},
		{"https://qyapi.weixin.qq.com:8443/cgi-bin/webhook/send?key=abc", "", false},
		{"https://user@qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc", "", false},
		{"https://evil.example.com/cgi-bin/webhook/send?key=abc", "", false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/upload_media?key=abc", "", false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send", "", false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=", "", false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=a%2Fb", "", false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=" + strings.Repeat("a", 129), "", false},
		{"not a url", "", false},
	} {
		key, ok := model.ParseWecomWebhookKey(tc.raw)
		assert.Equal(t, tc.ok, ok, tc.raw)
		assert.Equal(t, tc.key, key, tc.raw)
	}
	assert.Equal(t, model.WecomRobotWebhookURLPrefix+"****cdef", model.MaskWecomWebhookKey("0123456789abcdef"))
	assert.Equal(t, model.WecomRobotWebhookURLPrefix+"****", model.MaskWecomWebhookKey("1234567"))
}

func TestWecomRobotCRUD(t *testing.T) {
	db := setupWecomRobotTest(t)
	const otherKey = "fedcba9876543210-OTHER_key"
	idParam := func(id string) gin.Params { return gin.Params{{Key: "id", Value: id}} }
	storedRobot := func(id int) model.WecomRobot {
		var robot model.WecomRobot
		require.NoError(t, db.First(&robot, id).Error)
		return robot
	}

	// Create: defaults, masked address, no key in the response.
	created, raw := wecomRobotCall[wecomRobotView](t, http.MethodPost, "/api/wecom_robot/",
		wecomRobotBody("  Ops  ", wecomRobotURL(wecomRobotTestKey), `,"enabled":false`), nil, CreateWecomRobot)
	require.True(t, created.Success, raw)
	assert.NotContains(t, raw, wecomRobotTestKey)
	assert.Equal(t, "Ops", created.Data.Name)
	assert.Equal(t, "zh-CN", created.Data.Language)
	assert.False(t, created.Data.Enabled)
	assert.Zero(t, created.Data.LastSentAt)
	assert.Nil(t, created.Data.LastError)
	assert.True(t, strings.HasSuffix(created.Data.WebhookURLMasked, "****"+wecomRobotTestKey[len(wecomRobotTestKey)-4:]))
	firstID := created.Data.Id
	assert.False(t, storedRobot(firstID).Enabled)

	// Create validation failures.
	longName := strings.Repeat("群", 65)
	for _, tc := range []struct{ name, body, key, field string }{
		{"blank name", wecomRobotBody("   ", wecomRobotURL("k1"), ""), "Robot name is required", "name"},
		{"long name", wecomRobotBody(longName, wecomRobotURL("k1"), ""), "Robot name must not exceed 64 characters", "name"},
		{"duplicate name", wecomRobotBody(" OPS ", wecomRobotURL("k1"), ""), "A robot with this name already exists", "name"},
		{"empty url", wecomRobotBody("A", "", ""), "Webhook URL is required", "webhook_url"},
		{"bad url", wecomRobotBody("A", "https://evil.example.com/x?key=k1", ""), "Webhook URL must be a WeCom group robot address: https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...", "webhook_url"},
		{"duplicate key", wecomRobotBody("A", wecomRobotURL(wecomRobotTestKey), ""), "Another robot already uses this webhook URL", "webhook_url"},
		{"bad language", wecomRobotBody("A", wecomRobotURL("k1"), `,"language":"fr"`), "Unsupported message language", "language"},
	} {
		result, raw := wecomRobotCall[any](t, http.MethodPost, "/api/wecom_robot/", tc.body, nil, CreateWecomRobot)
		assert.False(t, result.Success, tc.name)
		assert.Equal(t, tc.key, result.MessageKey, tc.name)
		assert.Equal(t, tc.field, result.Field, tc.name)
		assert.NotContains(t, raw, wecomRobotTestKey, tc.name)
	}

	// Update: an empty address keeps the key and the last send state.
	require.NoError(t, model.RecordWecomRobotSend(firstID, wecomRobotTestKey, 1700000000, common.NewMessage("WeCom server returned HTTP {{status}}", map[string]any{"status": 502})))
	updated, raw := wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", "", `,"language":"en","enabled":true`), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	assert.NotContains(t, raw, wecomRobotTestKey)
	assert.Equal(t, "en", updated.Data.Language)
	stored := storedRobot(firstID)
	assert.Equal(t, wecomRobotTestKey, stored.WebhookKey)
	assert.Equal(t, "Ops2", stored.Name)
	assert.True(t, stored.Enabled)
	assert.EqualValues(t, 1700000000, stored.LastSentAt)
	assert.Equal(t, model.WecomRobotSendFailed, stored.LastSendStatus)
	assert.NotEmpty(t, stored.LastError)

	// The same key again, its own current key, is no duplicate and keeps the state.
	updated, raw = wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", wecomRobotURL(wecomRobotTestKey), ""), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	stored = storedRobot(firstID)
	assert.EqualValues(t, 1700000000, stored.LastSentAt)
	assert.NotEmpty(t, stored.LastError)
	assert.Equal(t, "en", stored.Language, "an omitted language keeps the stored one when editing")
	updated, raw = wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", "", `,"language":"  "`), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	assert.Equal(t, "en", updated.Data.Language)
	assert.Equal(t, "en", storedRobot(firstID).Language, "a blank language keeps the stored one when editing")

	// enabled=false is saved, and an edit that omits enabled keeps the stored value.
	updated, raw = wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", "", `,"enabled":false`), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	assert.False(t, storedRobot(firstID).Enabled)
	updated, raw = wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", "", ""), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	assert.False(t, storedRobot(firstID).Enabled, "an omitted enabled keeps the stored value when editing")

	// A second robot, listed in ID order; its key cannot be taken by the first one.
	second, raw := wecomRobotCall[wecomRobotView](t, http.MethodPost, "/api/wecom_robot/",
		wecomRobotBody("Second", wecomRobotURL(otherKey), `,"language":"zh-TW"`), nil, CreateWecomRobot)
	require.True(t, second.Success, raw)
	result, _ := wecomRobotCall[any](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", wecomRobotURL(otherKey), ""), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	assert.Equal(t, "Another robot already uses this webhook URL", result.MessageKey)
	result, _ = wecomRobotCall[any](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("second", "", ""), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	assert.Equal(t, "A robot with this name already exists", result.MessageKey)

	// A different key clears the last send state.
	updated, raw = wecomRobotCall[wecomRobotView](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID),
		wecomRobotBody("Ops2", wecomRobotURL("brand-new-key-9999"), ""), idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	require.True(t, updated.Success, raw)
	stored = storedRobot(firstID)
	assert.Equal(t, "brand-new-key-9999", stored.WebhookKey)
	assert.Zero(t, stored.LastSentAt)
	assert.Empty(t, stored.LastSendStatus)
	assert.Empty(t, stored.LastError)

	// Missing and invalid IDs.
	for _, id := range []string{"0", "abc"} {
		result, _ = wecomRobotCall[any](t, http.MethodPut, "/api/wecom_robot/"+id, wecomRobotBody("A", "", ""), idParam(id), UpdateWecomRobot)
		assert.Equal(t, "Invalid ID", result.MessageKey, id)
		result, _ = wecomRobotCall[any](t, http.MethodDelete, "/api/wecom_robot/"+id, "", idParam(id), DeleteWecomRobot)
		assert.Equal(t, "Invalid ID", result.MessageKey, id)
	}
	result, _ = wecomRobotCall[any](t, http.MethodPut, "/api/wecom_robot/999", wecomRobotBody("A", "", ""), idParam("999"), UpdateWecomRobot)
	assert.Equal(t, "Robot does not exist", result.MessageKey)
	result, _ = wecomRobotCall[any](t, http.MethodDelete, "/api/wecom_robot/999", "", idParam("999"), DeleteWecomRobot)
	assert.Equal(t, "Robot does not exist", result.MessageKey)
	result, _ = wecomRobotCall[any](t, http.MethodPut, "/api/wecom_robot/"+strconv.Itoa(firstID), "{", idParam(strconv.Itoa(firstID)), UpdateWecomRobot)
	assert.Equal(t, "Invalid parameters", result.MessageKey)

	// List: ID order, masked addresses, the failure as a message object, no key anywhere.
	require.NoError(t, model.RecordWecomRobotSend(second.Data.Id, otherKey, 1700000100,
		common.NewMessage("WeCom server returned HTTP {{status}}", map[string]any{"status": 502})))
	listed, raw := wecomRobotCall[[]wecomRobotView](t, http.MethodGet, "/api/wecom_robot/", "", nil, GetWecomRobots)
	require.True(t, listed.Success, raw)
	require.Len(t, listed.Data, 2)
	assert.Equal(t, []int{firstID, second.Data.Id}, []int{listed.Data[0].Id, listed.Data[1].Id})
	assert.Nil(t, listed.Data[0].LastError)
	require.NotNil(t, listed.Data[1].LastError)
	assert.Equal(t, "WeCom server returned HTTP {{status}}", listed.Data[1].LastError.Key)
	assert.EqualValues(t, 502, listed.Data[1].LastError.Params["status"])
	assert.True(t, strings.HasSuffix(listed.Data[1].WebhookURLMasked, "****_key"))
	for _, key := range []string{wecomRobotTestKey, otherKey, "brand-new-key-9999"} {
		assert.NotContains(t, raw, key)
	}
	require.NoError(t, model.RecordWecomRobotSend(second.Data.Id, otherKey, 1700000200, nil))
	stored = storedRobot(second.Data.Id)
	assert.Equal(t, model.WecomRobotSendSuccess, stored.LastSendStatus)
	assert.Empty(t, stored.LastError)
	require.NoError(t, model.RecordWecomRobotSend(12345, otherKey, 1, nil), "a robot deleted meanwhile is skipped")

	// Delete removes the row for good.
	deleted, raw := wecomRobotCall[any](t, http.MethodDelete, "/api/wecom_robot/"+strconv.Itoa(firstID), "", idParam(strconv.Itoa(firstID)), DeleteWecomRobot)
	require.True(t, deleted.Success, raw)
	listed, _ = wecomRobotCall[[]wecomRobotView](t, http.MethodGet, "/api/wecom_robot/", "", nil, GetWecomRobots)
	require.Len(t, listed.Data, 1)
	var count int64
	require.NoError(t, db.Unscoped().Model(&model.WecomRobot{}).Where("id = ?", firstID).Count(&count).Error)
	assert.Zero(t, count)

	// Audit: every attempt is logged in order, failures too, and never with an address or key.
	var logs []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action LIKE ?", "wecom_robot.%").Order("id").Find(&logs).Error)
	require.NotEmpty(t, logs)
	var actions []string
	for _, log := range logs {
		if !slices.Contains(actions, log.Action) {
			actions = append(actions, log.Action)
		}
		assert.NotContains(t, log.Content, "qyapi.weixin.qq.com")
		other, err := common.Marshal(log.Other)
		require.NoError(t, err)
		assert.NotContains(t, string(other), "qyapi.weixin.qq.com")
		for _, key := range []string{wecomRobotTestKey, otherKey, "brand-new-key-9999"} {
			assert.NotContains(t, log.Content, key)
			assert.NotContains(t, string(other), key)
		}
	}
	assert.Equal(t, []string{"wecom_robot.create", "wecom_robot.update", "wecom_robot.delete"}, actions)
	first := logs[0]
	require.NotNil(t, first.Other.Op)
	firstParams := providerMappingJSON(t, first.Other.Op.Params)
	assert.Equal(t, "wecom_robot.create", first.Action)
	assert.True(t, first.Success)
	assert.Equal(t, "Created WeCom robot #"+strconv.Itoa(firstID), first.Content)
	assert.EqualValues(t, firstID, firstParams["robot_id"])
	assert.Equal(t, "Ops", firstParams["name"])
	assert.Equal(t, false, firstParams["enabled"])
	assert.Equal(t, "zh-CN", firstParams["language"])

	var updates, failures int
	var sawChanged, sawUnchanged, sawDelete, sawDuplicateName bool
	for _, log := range logs {
		var logParams map[string]any
		if log.Other.Op != nil {
			logParams = providerMappingJSON(t, log.Other.Op.Params)
		}
		if !log.Success {
			failures++
			assert.Equal(t, "Failed to change the WeCom robot", log.Content)
		}
		switch {
		case log.Action == "wecom_robot.create" && !log.Success:
			// A failed create keeps the name it tried, trimmed, so a duplicate can be traced.
			sawDuplicateName = sawDuplicateName || logParams["name"] == "OPS"
		case log.Action == "wecom_robot.update" && log.Success:
			updates++
			changed, ok := logParams["webhook_changed"].(bool)
			require.True(t, ok)
			sawChanged = sawChanged || changed
			sawUnchanged = sawUnchanged || !changed
			assert.Contains(t, logParams, "name")
			assert.Contains(t, logParams, "enabled")
			assert.Contains(t, logParams, "language")
		case log.Action == "wecom_robot.delete" && log.Success:
			sawDelete = true
			assert.Equal(t, "Ops2", logParams["name"])
		}
	}
	assert.Equal(t, 6, updates)
	assert.True(t, sawChanged && sawUnchanged && sawDelete)
	assert.True(t, sawDuplicateName, "the failed create of a duplicate name records the name")
	assert.Positive(t, failures)
	assert.Equal(t, "wecom_robot.delete", logs[len(logs)-1].Action)
}

// A failed create records the name it tried only within the name limit: a Webhook URL pasted
// into the name box is longer, and its key must not reach the audit log, cut or whole.
func TestWecomRobotFailedCreateAuditOmitsOverlongName(t *testing.T) {
	setupWecomRobotTest(t)
	const key = "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d" // 36 characters, as WeCom issues them
	address := wecomRobotURL(key)                      // 89 characters
	result, raw := wecomRobotCall[any](t, http.MethodPost, "/api/wecom_robot/", wecomRobotBody(address, address, ""), nil, CreateWecomRobot)
	assert.False(t, result.Success)
	assert.Equal(t, "Robot name must not exceed 64 characters", result.MessageKey)
	assert.NotContains(t, raw, key)
	// A name at the limit, counted in characters as the name check counts, is still recorded.
	longest := strings.Repeat("群", 64)
	result, _ = wecomRobotCall[any](t, http.MethodPost, "/api/wecom_robot/", wecomRobotBody(longest, "", ""), nil, CreateWecomRobot)
	assert.Equal(t, "Webhook URL is required", result.MessageKey)

	var logs []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "wecom_robot.create").Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	for _, log := range logs {
		assert.False(t, log.Success)
		require.NotNil(t, log.Other.Op)
		assert.NotContains(t, log.Content, key)
	}
	assert.NotContains(t, providerMappingJSON(t, logs[0].Other.Op.Params), "name")
	assert.Equal(t, longest, providerMappingJSON(t, logs[1].Other.Op.Params)["name"])
	var storedOther []string
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Where("action = ?", "wecom_robot.create").Pluck("other", &storedOther).Error)
	require.Len(t, storedOther, 2)
	for _, other := range storedOther {
		assert.NotContains(t, other, key)
	}
}

type wecomFakeCall struct {
	At      time.Time // when the request arrived
	Key     string    // the key in the request address
	Body    string    // the raw request body
	Content string    // the text or Markdown content of the body
}

// wecomContent returns the text or Markdown content of a parsed request body.
func wecomContent(body map[string]any) string {
	msgType, _ := body["msgtype"].(string)
	inner, _ := body[msgType].(map[string]any)
	content, _ := inner["content"].(string)
	return content
}

func wecomContents(calls []wecomFakeCall) []string {
	contents := make([]string, 0, len(calls))
	for _, call := range calls {
		contents = append(contents, call.Content)
	}
	return contents
}

// wecomFakeServer stands in for WeCom until the test ends: sending goes straight to it,
// without SSRF checks or a Worker, with short waits and a queue of 3. handler answers each
// request, counted from 1, with an HTTP status and a body; status 0 drops the connection.
// calls lists the requests answered so far. A request is listed once its handler returns,
// so whatever the handler changed is in place when the request shows up.
func wecomFakeServer(t *testing.T, handler func(call int, body map[string]any) (status int, response string)) (*httptest.Server, func() []wecomFakeCall) {
	t.Helper()
	var mutex sync.Mutex
	var count int
	var answered []wecomFakeCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := time.Now()
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var body map[string]any
		_ = common.Unmarshal(raw, &body)
		mutex.Lock()
		count++
		call := count
		mutex.Unlock()
		status, response := handler(call, body)
		mutex.Lock()
		answered = append(answered, wecomFakeCall{At: at, Key: r.URL.Query().Get("key"), Body: string(raw), Content: wecomContent(body)})
		mutex.Unlock()
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	previousOptions, previousWorker := service.WecomRobotSendOptions, system_setting.WorkerUrl
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	t.Cleanup(func() {
		server.Close()
		service.WecomRobotSendOptions, system_setting.WorkerUrl = previousOptions, previousWorker
		*fetch = previousFetch
	})
	options := previousOptions
	options.BaseURL = server.URL + "/cgi-bin/webhook/send?key="
	options.Gap, options.Timeout = 200*time.Millisecond, 2*time.Second
	options.RetryDelays = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	options.RateLimitDelay, options.QueueSize = 20*time.Millisecond, 3
	service.WecomRobotSendOptions = options
	system_setting.WorkerUrl = ""
	fetch.EnableSSRFProtection = false
	service.InitHttpClient()
	return server, func() []wecomFakeCall {
		mutex.Lock()
		defer mutex.Unlock()
		return slices.Clone(answered)
	}
}

// wecomGate holds a fake WeCom request until the test releases it or ends.
type wecomGate struct {
	arrived, released chan struct{}
	arrive, release   func()
}

func newWecomGate() *wecomGate {
	gate := &wecomGate{arrived: make(chan struct{}), released: make(chan struct{})}
	gate.arrive = sync.OnceFunc(func() { close(gate.arrived) })
	gate.release = sync.OnceFunc(func() { close(gate.released) })
	return gate
}

// hold runs in the fake server's handler: it reports the request and waits.
func (g *wecomGate) hold(t *testing.T) {
	g.arrive()
	select {
	case <-g.released:
	case <-t.Context().Done():
	}
}

func (g *wecomGate) waitArrived(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		select {
		case <-g.arrived:
			return true
		default:
			return false
		}
	}, 5*time.Second, 5*time.Millisecond, "the request never reached the fake WeCom server")
}

func createWecomRobot(t *testing.T, name, key, language string, enabled bool) *model.WecomRobot {
	t.Helper()
	robot, err := model.CreateWecomRobot(model.WecomRobotInput{Name: name, WebhookURL: wecomRobotURL(key), Language: language, Enabled: &enabled})
	require.NoError(t, err)
	return robot
}

func storedWecomRobot(t *testing.T, db *gorm.DB, id int) model.WecomRobot {
	t.Helper()
	var robot model.WecomRobot
	require.NoError(t, db.First(&robot, id).Error)
	return robot
}

// waitWecomRobotResult waits until the fake server has answered at least n requests and the
// robot's last send status is want, and returns the stored robot.
func waitWecomRobotResult(t *testing.T, db *gorm.DB, id int, calls func() []wecomFakeCall, n int, want string) model.WecomRobot {
	t.Helper()
	require.Eventually(t, func() bool {
		var robot model.WecomRobot
		return len(calls()) >= n && db.First(&robot, id).Error == nil && robot.LastSendStatus == want
	}, 5*time.Second, 10*time.Millisecond)
	return storedWecomRobot(t, db, id)
}

// clearWecomRobotStatus forgets the robot's last result. A fake server calls it on the last
// request of a test whose earlier message ended the same way, so that waiting for the last
// result cannot be satisfied by the earlier one.
func clearWecomRobotStatus(t *testing.T, db *gorm.DB, id int) {
	assert.NoError(t, db.Model(&model.WecomRobot{}).Where("id = ?", id).Update("last_send_status", "").Error)
}

func wecomRender(kind service.WecomMessageType, content string) func(string) service.WecomMessage {
	return func(string) service.WecomMessage { return service.WecomMessage{Type: kind, Content: content} }
}

func wecomAnswer(int, map[string]any) (int, string) {
	return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
}

func TestWecomContentTruncation(t *testing.T) {
	text := strings.Repeat("企", 700) // 2100 字节
	got := service.TruncateWecomContent(service.WecomMessageText, text)
	assert.LessOrEqual(t, len(got), 2048)
	assert.True(t, utf8.ValidString(got))
	assert.True(t, strings.HasSuffix(got, "…"))
	assert.Equal(t, "短消息", service.TruncateWecomContent(service.WecomMessageText, "短消息"))
	md := strings.Repeat("a", 4096)
	assert.Equal(t, md, service.TruncateWecomContent(service.WecomMessageMarkdown, md))
	assert.LessOrEqual(t, len(service.TruncateWecomContent(service.WecomMessageMarkdown, md+"b")), 4096)
}

func TestWecomRobotTestMessageSuccess(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, wecomAnswer)

	content := `<font color="info">ok</font>`
	require.Nil(t, service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageMarkdown, Content: content}))
	sent := calls()
	require.Len(t, sent, 1)
	assert.Equal(t, wecomRobotTestKey, sent[0].Key)
	var body map[string]any
	require.NoError(t, common.UnmarshalJsonStr(sent[0].Body, &body))
	assert.Equal(t, map[string]any{"msgtype": "markdown", "markdown": map[string]any{"content": content}}, body)
	// WeCom rejects escaped characters (errcode 40033), so the tag goes out as it is.
	assert.Contains(t, sent[0].Body, "<font")
	assert.NotContains(t, sent[0].Body, `\`+"u003c")
	stored := storedWecomRobot(t, db, robot.Id)
	assert.Equal(t, model.WecomRobotSendSuccess, stored.LastSendStatus)
	assert.Positive(t, stored.LastSentAt)
	assert.Empty(t, stored.LastError)
}

func TestWecomRobotErrorClassification(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	longErrmsg := strings.Repeat("x", 600)
	cases := []struct {
		name     string
		status   int // 0 drops the connection
		response string
		key      string
		params   map[string]any
	}{
		{"address invalid", http.StatusOK, `{"errcode":93000,"errmsg":"invalid webhook url"}`,
			"The robot address is invalid, or the robot has been removed from the group chat", map[string]any{"errcode": 93000}},
		{"robot disabled", http.StatusOK, `{"errcode":93004,"errmsg":"robot is disabled"}`,
			"The robot has been disabled in WeCom", map[string]any{"errcode": 93004}},
		{"rate limited", http.StatusOK, `{"errcode":45009,"errmsg":"api freq out of limit"}`,
			"Sending too frequently, please try again later", map[string]any{"errcode": 45009}},
		{"concurrency limited", http.StatusOK, `{"errcode":45033,"errmsg":"api concurrent out of limit"}`,
			"Sending too frequently, please try again later", map[string]any{"errcode": 45033}},
		{"too long", http.StatusOK, `{"errcode":45002,"errmsg":"content size out of limit"}`,
			"The message exceeds the WeCom length limit", map[string]any{"errcode": 45002}},
		{"other errcode", http.StatusOK, `{"errcode":40058,"errmsg":"invalid parameter"}`,
			"WeCom returned error {{errcode}}: {{errmsg}}", map[string]any{"errcode": 40058, "errmsg": "invalid parameter"}},
		// The key in errmsg is masked before the 500-character cut.
		{"errmsg naming the key", http.StatusOK, `{"errcode":40058,"errmsg":"bad key ` + wecomRobotTestKey + ` ` + longErrmsg + `"}`,
			"WeCom returned error {{errcode}}: {{errmsg}}", map[string]any{"errcode": 40058, "errmsg": ("bad key **** " + longErrmsg)[:500]}},
		{"HTTP error", http.StatusBadGateway, "bad gateway", "WeCom server returned HTTP {{status}}", map[string]any{"status": 502}},
		{"not JSON", http.StatusOK, "not json", "WeCom server returned an unrecognized response", nil},
		{"no errcode", http.StatusOK, "{}", "WeCom server returned an unrecognized response", nil},
		// The client error names the full address; the reason must not.
		{"connection dropped", 0, "", "Could not connect to the WeCom server", nil},
	}
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		if call > len(cases) {
			return http.StatusInternalServerError, "unexpected request"
		}
		return cases[call-1].status, cases[call-1].response
	})

	for i, tc := range cases {
		failure := service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageText, Content: tc.name})
		require.NotNil(t, failure, tc.name)
		assert.Len(t, calls(), i+1, "%s: a test message is sent once, never retried", tc.name)
		assert.Equal(t, tc.key, failure.Key, tc.name)
		assert.Equal(t, tc.params, failure.Params, tc.name)
		returned, err := common.Marshal(failure)
		require.NoError(t, err)
		assert.NotContains(t, string(returned), wecomRobotTestKey, tc.name)

		stored := storedWecomRobot(t, db, robot.Id)
		assert.Equal(t, model.WecomRobotSendFailed, stored.LastSendStatus, tc.name)
		assert.NotContains(t, stored.LastError, wecomRobotTestKey, tc.name)
		var recorded common.Message
		require.NoError(t, common.UnmarshalJsonStr(stored.LastError, &recorded), tc.name)
		assert.Equal(t, tc.key, recorded.Key, tc.name)
		if code, ok := tc.params["errcode"]; ok {
			assert.EqualValues(t, code, recorded.Params["errcode"], tc.name)
		}
	}
}

func TestWecomRobotQueueSendsInOrderWithRetry(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		switch call {
		case 1:
			return http.StatusOK, `{"errcode":-1}`
		case 2:
			return http.StatusServiceUnavailable, "unavailable"
		case 4:
			clearWecomRobotStatus(t, db, robot.Id)
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	for _, content := range []string{"one", "two"} {
		service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, content))
	}
	waitWecomRobotResult(t, db, robot.Id, calls, 4, model.WecomRobotSendSuccess)
	assert.Equal(t, []string{"one", "one", "one", "two"}, wecomContents(calls()))
}

func TestWecomRobotQueueStopsOnPermanentError(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(int, map[string]any) (int, string) { return http.StatusOK, `{"errcode":93000}` })

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "gone"))
	stored := waitWecomRobotResult(t, db, robot.Id, calls, 1, model.WecomRobotSendFailed)
	assert.Len(t, calls(), 1)
	var failure common.Message
	require.NoError(t, common.UnmarshalJsonStr(stored.LastError, &failure))
	assert.Equal(t, "The robot address is invalid, or the robot has been removed from the group chat", failure.Key)
}

func TestWecomRobotQueueRetriesRateLimitAfterDelay(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		if call == 1 {
			return http.StatusOK, `{"errcode":45009}`
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})
	// Longer than Gap, so the wait can only come from the rate limit delay.
	service.WecomRobotSendOptions.RateLimitDelay = 500 * time.Millisecond

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "limited"))
	waitWecomRobotResult(t, db, robot.Id, calls, 2, model.WecomRobotSendSuccess)
	sent := calls()
	require.Len(t, sent, 2)
	assert.GreaterOrEqual(t, sent[1].At.Sub(sent[0].At), 500*time.Millisecond)
}

func TestWecomRobotQueueGivesUpAfterThreeAttempts(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(int, map[string]any) (int, string) { return http.StatusOK, `{"errcode":-1}` })

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "busy"))
	waitWecomRobotResult(t, db, robot.Id, calls, 3, model.WecomRobotSendFailed)
	assert.Len(t, calls(), 3)
}

func TestWecomRobotPacing(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		if call == 3 {
			clearWecomRobotStatus(t, db, robot.Id)
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	require.Nil(t, service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageText, Content: "test"}))
	for _, content := range []string{"queued 1", "queued 2"} {
		service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, content))
	}
	waitWecomRobotResult(t, db, robot.Id, calls, 3, model.WecomRobotSendSuccess)
	sent := calls()
	require.Len(t, sent, 3)
	for i := range len(sent) - 1 {
		assert.GreaterOrEqual(t, sent[i+1].At.Sub(sent[i].At), 200*time.Millisecond, "between requests %d and %d", i+1, i+2)
	}
}

func TestWecomRobotQueueRereadsRobot(t *testing.T) {
	db := setupWecomRobotTest(t)
	const newKey = "wecom-b-key-0002"
	robotA := createWecomRobot(t, "A", "wecom-a-key-0001", "zh-CN", true)
	robotB := createWecomRobot(t, "B", "wecom-b-key-0001", "zh-CN", true)
	disabledRobot := createWecomRobot(t, "Disabled", "wecom-c-key-0001", "zh-CN", false)
	deletedRobot := createWecomRobot(t, "Deleted", "wecom-d-key-0001", "zh-CN", true)
	_, _, err := model.DeleteWecomRobot(deletedRobot.Id)
	require.NoError(t, err)
	holdA, holdB := newWecomGate(), newWecomGate()
	beforeB2 := make(chan model.WecomRobot, 1)
	_, calls := wecomFakeServer(t, func(_ int, body map[string]any) (int, string) {
		switch wecomContent(body) {
		case "A1":
			holdA.hold(t)
		case "B1":
			holdB.hold(t)
		case "B2":
			var stored model.WecomRobot
			assert.NoError(t, db.First(&stored, robotB.Id).Error)
			select {
			case beforeB2 <- stored:
			default:
			}
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	// A is disabled while its first message is being sent: the other two are dropped.
	for _, content := range []string{"A1", "A2", "A3"} {
		service.SendWecomRobotMessage([]int{robotA.Id}, wecomRender(service.WecomMessageText, content))
	}
	holdA.waitArrived(t)
	disabled := false
	_, _, err = model.UpdateWecomRobot(robotA.Id, model.WecomRobotInput{Name: robotA.Name, Enabled: &disabled})
	require.NoError(t, err)
	holdA.release()
	waitWecomRobotResult(t, db, robotA.Id, calls, 1, model.WecomRobotSendSuccess)

	// B's address changes while its first message is being sent: the second goes to the new key.
	for _, content := range []string{"B1", "B2"} {
		service.SendWecomRobotMessage([]int{robotB.Id}, wecomRender(service.WecomMessageText, content))
	}
	holdB.waitArrived(t)
	_, keyChanged, err := model.UpdateWecomRobot(robotB.Id, model.WecomRobotInput{Name: robotB.Name, WebhookURL: wecomRobotURL(newKey)})
	require.NoError(t, err)
	require.True(t, keyChanged)
	holdB.release()
	waitWecomRobotResult(t, db, robotB.Id, calls, 3, model.WecomRobotSendSuccess)
	select {
	case stored := <-beforeB2:
		// B1 went out with the old key; its result must not land on the state the key change cleared.
		assert.Empty(t, stored.LastSendStatus)
		assert.Zero(t, stored.LastSentAt)
		assert.Empty(t, stored.LastError)
	default:
		require.FailNow(t, "B2 never reached the fake WeCom server")
	}

	// A deleted robot and a disabled one are skipped before their message is rendered.
	rendered := 0
	assert.NotPanics(t, func() {
		service.SendWecomRobotMessage([]int{deletedRobot.Id, disabledRobot.Id}, func(string) service.WecomMessage {
			rendered++
			return service.WecomMessage{Type: service.WecomMessageText, Content: "skipped"}
		})
	})
	assert.Zero(t, rendered)

	var sent []string
	for _, call := range calls() {
		sent = append(sent, call.Key+" "+call.Content)
	}
	assert.Equal(t, []string{robotA.WebhookKey + " A1", robotB.WebhookKey + " B1", newKey + " B2"}, sent)
}

// The retry of a failed send reads the robot again: an address changed meanwhile is used,
// and the result is recorded with the new key.
func TestWecomRobotRetryUsesChangedKey(t *testing.T) {
	db := setupWecomRobotTest(t)
	const oldKey, newKey = "wecom-old-key-0001", "wecom-new-key-0002"
	robot := createWecomRobot(t, "Ops", oldKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		if call == 1 {
			_, keyChanged, err := model.UpdateWecomRobot(robot.Id, model.WecomRobotInput{Name: robot.Name, WebhookURL: wecomRobotURL(newKey)})
			assert.NoError(t, err)
			assert.True(t, keyChanged)
			return http.StatusOK, `{"errcode":-1}`
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "retried"))
	require.Eventually(t, func() bool { return len(calls()) >= 2 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, []string{oldKey, newKey}, []string{calls()[0].Key, calls()[1].Key}, "the retry goes to the changed address")
	stored := waitWecomRobotResult(t, db, robot.Id, calls, 2, model.WecomRobotSendSuccess)
	assert.Equal(t, newKey, stored.WebhookKey)
	assert.Len(t, calls(), 2)
}

// A robot disabled while its message waits for a retry gets no further send and no status:
// the worker reads it again before the retry and drops the message.
func TestWecomRobotRetryDropsDisabledRobot(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	// Signals the worker's read that finds the robot disabled. While it is disabled, the test
	// reads it no other way, so that read is the worker's decision to send or not.
	reread := make(chan struct{})
	signalReread := sync.OnceFunc(func() { close(reread) })
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("wecom_test:reread", func(tx *gorm.DB) {
		if read, ok := tx.Statement.Dest.(*model.WecomRobot); ok && read.Id == robot.Id && !read.Enabled {
			signalReread()
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove("wecom_test:reread") })
	statusAtSecond := make(chan string, 1)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		switch call {
		case 1:
			disabled := false
			_, _, err := model.UpdateWecomRobot(robot.Id, model.WecomRobotInput{Name: robot.Name, Enabled: &disabled})
			assert.NoError(t, err)
			return http.StatusOK, `{"errcode":-1}`
		case 2:
			// The first message is done with by now. Pluck reads no robot, so it signals nothing.
			var status string
			assert.NoError(t, db.Model(&model.WecomRobot{}).Where("id = ?", robot.Id).Pluck("last_send_status", &status).Error)
			select {
			case statusAtSecond <- status:
			default:
			}
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "first"))
	select {
	case <-reread:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the worker did not read the robot again before the retry", "requests: %v", wecomContents(calls()))
	}
	// Enabled again only after that read, a next message follows the first one through the
	// queue, so anything the first one still sent or recorded would come before it.
	enabled := true
	_, _, err := model.UpdateWecomRobot(robot.Id, model.WecomRobotInput{Name: robot.Name, Enabled: &enabled})
	require.NoError(t, err)
	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "second"))
	waitWecomRobotResult(t, db, robot.Id, calls, 2, model.WecomRobotSendSuccess)
	assert.Equal(t, []string{"first", "second"}, wecomContents(calls()))
	select {
	case status := <-statusAtSecond:
		assert.Empty(t, status, "the dropped message records no status")
	default:
		require.FailNow(t, "the second message never reached the fake WeCom server")
	}
}

func TestWecomRobotQueueFullDiscards(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	holdFirst := newWecomGate()
	_, calls := wecomFakeServer(t, func(_ int, body map[string]any) (int, string) {
		switch wecomContent(body) {
		case "m1":
			holdFirst.hold(t)
		case "m4":
			clearWecomRobotStatus(t, db, robot.Id)
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})

	service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, "m1"))
	holdFirst.waitArrived(t)
	// m1 is being sent, so the queue of 3 takes m2 to m4 and m5 is discarded.
	for _, content := range []string{"m2", "m3", "m4", "m5"} {
		service.SendWecomRobotMessage([]int{robot.Id}, wecomRender(service.WecomMessageText, content))
	}
	stored := storedWecomRobot(t, db, robot.Id)
	assert.Equal(t, model.WecomRobotSendFailed, stored.LastSendStatus)
	var failure common.Message
	require.NoError(t, common.UnmarshalJsonStr(stored.LastError, &failure))
	assert.Equal(t, "Too many queued messages, the message was discarded", failure.Key)

	holdFirst.release()
	waitWecomRobotResult(t, db, robot.Id, calls, 4, model.WecomRobotSendSuccess)
	assert.Equal(t, []string{"m1", "m2", "m3", "m4"}, wecomContents(calls()))
}

func TestWecomRobotSendsInRobotLanguage(t *testing.T) {
	db := setupWecomRobotTest(t)
	english := createWecomRobot(t, "English", "wecom-en-key-0001", "en", true)
	traditional := createWecomRobot(t, "Traditional", "wecom-tw-key-0001", "zh-TW", true)
	_, calls := wecomFakeServer(t, wecomAnswer)

	service.SendWecomRobotMessage([]int{english.Id, traditional.Id}, func(lang string) service.WecomMessage {
		return service.WecomMessage{Type: service.WecomMessageText, Content: lang}
	})
	waitWecomRobotResult(t, db, english.Id, calls, 2, model.WecomRobotSendSuccess)
	waitWecomRobotResult(t, db, traditional.Id, calls, 2, model.WecomRobotSendSuccess)
	contents := map[string]string{}
	for _, call := range calls() {
		contents[call.Key] = call.Content
	}
	assert.Equal(t, map[string]string{english.WebhookKey: "en", traditional.WebhookKey: "zh-TW"}, contents)
}

// sendWecomTestMessageWithin sends a test message to the robot and fails the test unless the
// send gives up within limit; a stuck send would otherwise hang the test.
func sendWecomTestMessageWithin(t *testing.T, robot *model.WecomRobot, limit time.Duration) *common.Message {
	t.Helper()
	done := make(chan *common.Message, 1)
	go func() {
		done <- service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageText, Content: "stuck"})
	}()
	var failure *common.Message
	require.Eventually(t, func() bool {
		select {
		case failure = <-done:
			return true
		default:
			return false
		}
	}, limit, 10*time.Millisecond, "the send did not give up within %s", limit)
	return failure
}

func TestWecomRobotDirectSendTimesOut(t *testing.T) {
	setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	stuck := newWecomGate() // never released: WeCom does not answer until the test ends
	wecomFakeServer(t, func(int, map[string]any) (int, string) {
		stuck.hold(t)
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})
	service.WecomRobotSendOptions.Timeout = 300 * time.Millisecond

	failure := sendWecomTestMessageWithin(t, robot, service.WecomRobotSendOptions.Timeout+3*time.Second)
	require.NotNil(t, failure)
	assert.Equal(t, "Could not connect to the WeCom server", failure.Key)
	stuck.waitArrived(t)
}

func TestWecomRobotWorkerSendTimesOut(t *testing.T) {
	setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, wecomAnswer)
	type workerCall struct {
		contentType string
		request     service.WorkerRequest
	}
	arrived := make(chan workerCall, 1)
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request service.WorkerRequest
		assert.NoError(t, common.DecodeJson(r.Body, &request))
		select {
		case arrived <- workerCall{contentType: r.Header.Get("Content-Type"), request: request}:
		default:
		}
		// The Worker does not answer until the sender gives up or the test ends.
		select {
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(worker.Close)
	previousWorkerURL, previousAllowHTTP := system_setting.WorkerUrl, system_setting.WorkerAllowHttpImageRequestEnabled
	t.Cleanup(func() {
		system_setting.WorkerUrl, system_setting.WorkerAllowHttpImageRequestEnabled = previousWorkerURL, previousAllowHTTP
	})
	// The fake WeCom address is http, which the Worker path refuses unless this is on.
	system_setting.WorkerUrl, system_setting.WorkerAllowHttpImageRequestEnabled = worker.URL, true
	service.WecomRobotSendOptions.Timeout = 300 * time.Millisecond

	failure := sendWecomTestMessageWithin(t, robot, service.WecomRobotSendOptions.Timeout+3*time.Second)
	require.NotNil(t, failure)
	assert.Equal(t, "Could not send through the Worker proxy", failure.Key)
	select {
	case call := <-arrived:
		assert.Equal(t, "application/json", call.contentType)
		assert.Equal(t, http.MethodPost, call.request.Method)
		assert.Equal(t, service.WecomRobotSendOptions.BaseURL+wecomRobotTestKey, call.request.URL)
	default:
		require.FailNow(t, "the request never reached the fake Worker")
	}
	assert.Empty(t, calls(), "a send through the Worker does not reach WeCom directly")
}

// An address the request protection settings block gets that reason with the Worker on or
// off, and reaches neither the Worker nor WeCom.
func TestWecomRobotBlockedAddress(t *testing.T) {
	setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, wecomAnswer)
	var workerRequests atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		workerRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(worker.Close)
	// wecomFakeServer restores the fetch settings and the Worker address.
	previousAllowHTTP := system_setting.WorkerAllowHttpImageRequestEnabled
	t.Cleanup(func() { system_setting.WorkerAllowHttpImageRequestEnabled = previousAllowHTTP })
	fetch := system_setting.GetFetchSetting()
	// The fake WeCom server listens on 127.0.0.1, which the protection blocks.
	fetch.EnableSSRFProtection, fetch.AllowPrivateIp = true, false
	system_setting.WorkerAllowHttpImageRequestEnabled = true

	for _, workerURL := range []string{worker.URL, ""} {
		system_setting.WorkerUrl = workerURL
		failure := service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageText, Content: "blocked"})
		require.NotNil(t, failure, "Worker %q", workerURL)
		assert.Equal(t, "The WeCom address is blocked by the request protection settings", failure.Key, "Worker %q", workerURL)
	}
	assert.Empty(t, calls())
	assert.Zero(t, workerRequests.Load())
}

// A database error is logged with its text, so a failing database shows in the log; the
// key never does, even when the text quotes it.
func TestWecomRobotDatabaseErrorsAreLogged(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, wecomAnswer)
	var output bytes.Buffer
	common.LogWriterMu.Lock()
	previousWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &output
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previousWriter
		common.LogWriterMu.Unlock()
	})
	// Without the table, reading a robot fails with the database's own error.
	require.NoError(t, db.Migrator().RenameTable("wecom_robots", "wecom_robots_moved"))
	t.Cleanup(func() { require.NoError(t, db.Migrator().RenameTable("wecom_robots_moved", "wecom_robots")) })
	_, readErr := model.GetWecomRobot(robot.Id)
	require.ErrorContains(t, readErr, "wecom_robots")
	// Saving a send status fails with an error that quotes the key, as a driver might.
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("wecom_test:save_fails", func(tx *gorm.DB) {
		if tx.Statement.Table == "wecom_robots" {
			tx.AddError(errors.New("update rejected for key " + wecomRobotTestKey))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove("wecom_test:save_fails") })

	rendered := 0
	service.SendWecomRobotMessage([]int{robot.Id}, func(string) service.WecomMessage {
		rendered++
		return service.WecomMessage{Type: service.WecomMessageText, Content: "unread"}
	})
	assert.Zero(t, rendered, "a robot that cannot be read gets no message")
	require.Nil(t, service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageText, Content: "sent"}))
	assert.Len(t, calls(), 1)

	common.LogWriterMu.Lock()
	logs := output.String()
	common.LogWriterMu.Unlock()
	assert.Contains(t, logs, common.LogText("WeCom robot #%d could not be read from the database: %v", robot.Id, readErr))
	assert.Contains(t, logs, common.LogText("WeCom robot #%d send status could not be saved: %s", robot.Id, "update rejected for key ****"))
	assert.NotContains(t, logs, wecomRobotTestKey)
}

func TestWecomRobotTestEndpoint(t *testing.T) {
	db := setupWecomRobotTest(t)
	require.NoError(t, i18n.Init())
	zh := createWecomRobot(t, "财务群", wecomRobotTestKey, "zh-CN", true)
	disabled := createWecomRobot(t, "停用群", wecomRobotTestKey+"-2", "zh-CN", false)
	en := createWecomRobot(t, "Ops", wecomRobotTestKey+"-3", "en", true)
	failing := createWecomRobot(t, "失败群", wecomRobotTestKey+"-4", "zh-CN", true)
	_, calls := wecomFakeServer(t, func(_ int, _ map[string]any) (int, string) {
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})
	send := func(id string) wecomRobotResult[any] {
		result, _ := wecomRobotCall[any](t, http.MethodPost, "/api/wecom_robot/"+id+"/test", "", gin.Params{{Key: "id", Value: id}}, SendWecomRobotTest)
		return result
	}

	result := send(strconv.Itoa(zh.Id))
	assert.True(t, result.Success)
	assert.Equal(t, "Test message sent", result.MessageKey)
	require.Len(t, calls(), 1)
	assert.Equal(t, "**企业微信通知测试**\n这是来自「"+common.SystemName+"」的测试消息，机器人「财务群」<font color=\"info\">配置成功</font>。", calls()[0].Content)

	// A disabled robot can be tested too.
	assert.True(t, send(strconv.Itoa(disabled.Id)).Success)
	require.Len(t, calls(), 2)

	assert.True(t, send(strconv.Itoa(en.Id)).Success)
	require.Len(t, calls(), 3)
	assert.True(t, strings.HasPrefix(calls()[2].Content, "**WeCom notification test**"))

	// WeCom refuses: the failure is the answer and the robot's last send.
	_, _ = wecomFakeServer(t, func(_ int, _ map[string]any) (int, string) {
		return http.StatusOK, `{"errcode":93000,"errmsg":"invalid webhook url"}`
	})
	result = send(strconv.Itoa(failing.Id))
	assert.False(t, result.Success)
	assert.Equal(t, "The robot address is invalid, or the robot has been removed from the group chat", result.MessageKey)
	assert.Equal(t, model.WecomRobotSendFailed, storedWecomRobot(t, db, failing.Id).LastSendStatus)
	listed, _ := wecomRobotCall[[]wecomRobotView](t, http.MethodGet, "/api/wecom_robot/", "", nil, GetWecomRobots)
	var listedStatus string
	for _, view := range listed.Data {
		if view.Id == failing.Id {
			listedStatus = view.LastSendStatus
		}
	}
	assert.Equal(t, "failed", listedStatus)

	assert.Equal(t, "Robot does not exist", send("9999").MessageKey)
	assert.Equal(t, "Invalid ID", send("abc").MessageKey)

	var logs []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "wecom_robot.test").Order("id").Find(&logs).Error)
	var succeeded, failed int
	for _, log := range logs {
		other, err := common.Marshal(log.Other)
		require.NoError(t, err)
		for _, key := range []string{wecomRobotTestKey, wecomRobotTestKey + "-2", wecomRobotTestKey + "-3", wecomRobotTestKey + "-4"} {
			assert.NotContains(t, log.Content, key)
			assert.NotContains(t, string(other), key)
		}
		assert.NotContains(t, log.Content, "qyapi.weixin.qq.com")
		assert.NotContains(t, string(other), "qyapi.weixin.qq.com")
		require.NotNil(t, log.Other.Op)
		params := providerMappingJSON(t, log.Other.Op.Params)
		if log.Success {
			succeeded++
			assert.NotContains(t, params, "errcode")
			assert.Contains(t, params, "robot_id")
			assert.Contains(t, params, "name")
		}
		if params["errcode"] != nil {
			failed++
			assert.EqualValues(t, 93000, params["errcode"])
			assert.False(t, log.Success)
			assert.EqualValues(t, failing.Id, params["robot_id"])
			assert.Equal(t, "失败群", params["name"])
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 1, failed)
}
