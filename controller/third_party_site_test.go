package controller

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var thirdPartySiteActor = &model.User{Id: 1, Username: "site-admin", Role: common.RoleAdminUser}

type thirdPartySiteResult[T any] struct {
	Success    bool   `json:"success"`
	Message    string `json:"message"`
	MessageKey string `json:"message_key"`
	Field      string `json:"field"`
	Data       T      `json:"data"`
}

type thirdPartySitePage struct {
	Page     int                    `json:"page"`
	PageSize int                    `json:"page_size"`
	Total    int                    `json:"total"`
	Items    []model.ThirdPartySite `json:"items"`
}

func setupThirdPartySiteTest(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "third_party_site.db")
	require.NoError(t, model.InitDB())
	database := model.DB
	sqlDB, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = database
	common.SetLogDatabaseType(common.MainDatabaseType())
	// Editing and deleting a site also update its receivable bill rows in the same transaction,
	// and writing a daily bill as success settles its whole-site provider in the same transaction.
	require.NoError(t, database.AutoMigrate(&model.ThirdPartySite{}, &model.ReceivableBill{}, &model.ReceivableBillHour{},
		&model.ReceivableBillReminder{},
		&model.PayablePullTask{}, &model.PayablePullSite{}, &model.PayableChannelUsage{}, &model.PayableProviderOverride{},
		&model.PayableSettlementMethod{}, &model.PayableUsageSettlement{}))
	clearSites := func() {
		require.NoError(t, database.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&model.ThirdPartySite{}).Error)
	}
	clearSites()
	t.Cleanup(clearSites)
	versionQuery := "SELECT VERSION()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, database.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database=%s version=%s", common.MainDatabaseType(), version)
	return database
}

func thirdPartySiteBody(t *testing.T, overrides map[string]any) string {
	t.Helper()
	body := map[string]any{
		"name":                "Alpha",
		"type":                "newapi",
		"base_url":            "https://alpha.example.com",
		"remote_user_id":      7,
		"api_key":             "remote-access-token",
		"receivable_discount": 0.85,
	}
	for key, value := range overrides {
		if value == nil {
			delete(body, key)
			continue
		}
		body[key] = value
	}
	encoded, err := common.Marshal(body)
	require.NoError(t, err)
	return string(encoded)
}

func thirdPartySiteCall[T any](t *testing.T, method, target, body string, params gin.Params, handler gin.HandlerFunc) (string, thirdPartySiteResult[T]) {
	t.Helper()
	response := channelSupplierRequest(t, method, target, body, thirdPartySiteActor, params, handler)
	require.Equal(t, http.StatusOK, response.Code)
	var result thirdPartySiteResult[T]
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return response.Body.String(), result
}

func TestThirdPartySiteCreateValidation(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	_, first := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"name": "Alpha Site"}), nil, CreateThirdPartySite)
	require.True(t, first.Success, first.Message)

	const (
		urlKey      = "Base URL must be an http or https address without credentials, query or fragment"
		discountKey = "Receivable discount must be greater than 0 and at most 1, with at most 4 decimal places"
		startKey    = "Bill start date must be a valid date"
	)
	beijingNow := time.Now().In(model.ReceivableBillLocation)
	type validationCase struct {
		name      string
		overrides map[string]any
		rawBody   string
		key       string
		field     string
	}
	cases := []validationCase{
		{name: "blank name", overrides: map[string]any{"name": "  "}, key: "Site name is required", field: "name"},
		{name: "name too long", overrides: map[string]any{"name": strings.Repeat("站", 129)}, key: "Site name must not exceed 128 characters", field: "name"},
		{name: "duplicate name", overrides: map[string]any{"name": " alpha site "}, key: "A site with this name already exists", field: "name"},
		{name: "unsupported type", overrides: map[string]any{"type": "openai"}, key: "Unsupported site type", field: "type"},
		{name: "long base url", overrides: map[string]any{"base_url": "https://example.com/" + strings.Repeat("a", 1005)}, key: "Base URL must not exceed 1024 characters", field: "base_url"},
		{name: "remote user zero", overrides: map[string]any{"remote_user_id": 0}, key: "Remote user ID must be a positive integer", field: "remote_user_id"},
		{name: "remote user negative", overrides: map[string]any{"remote_user_id": -1}, key: "Remote user ID must be a positive integer", field: "remote_user_id"},
		{name: "blank api key", overrides: map[string]any{"api_key": "   "}, key: "ApiKey is required", field: "api_key"},
		{name: "missing api key", overrides: map[string]any{"api_key": nil}, key: "ApiKey is required", field: "api_key"},
		{name: "long api key", overrides: map[string]any{"api_key": strings.Repeat("k", 4097)}, key: "ApiKey must not exceed 4096 characters", field: "api_key"},
		{name: "group too long", overrides: map[string]any{"group": strings.Repeat("组", 65)}, key: "Group must not exceed 64 characters", field: "group"},
		{name: "group with comma", overrides: map[string]any{"group": "华东,华南"}, key: "Group must not contain commas", field: "group"},
		{name: "start date not a day", overrides: map[string]any{"bill_start_date": 20261131}, key: startKey, field: "bill_start_date"},
		{name: "start date too short", overrides: map[string]any{"bill_start_date": 2026113}, key: startKey, field: "bill_start_date"},
		{name: "start date negative", overrides: map[string]any{"bill_start_date": -1}, key: startKey, field: "bill_start_date"},
		{name: "start date tomorrow", overrides: map[string]any{"bill_start_date": model.ReceivableBillDate(beijingNow.AddDate(0, 0, 1))},
			key: "Bill start date cannot be later than today", field: "bill_start_date"},
		{name: "start date a year and a day ago", overrides: map[string]any{"bill_start_date": model.ReceivableBillDate(beijingNow.AddDate(-1, 0, -1))},
			key: "Bill start date cannot be earlier than one year ago", field: "bill_start_date"},
		{name: "malformed body", rawBody: "{", key: "Invalid parameters", field: ""},
	}
	for _, baseURL := range []string{"", "example.com", "ftp://example.com", "https://", "https://user:pass@example.com",
		"https://example.com/?", "https://example.com/#", "https://example.com/api?x=1", "https://example.com#top",
		"//example.com", "https://exa mple.com"} {
		cases = append(cases, validationCase{name: "base url " + baseURL, overrides: map[string]any{"base_url": baseURL}, key: urlKey, field: "base_url"})
	}
	for _, discount := range []float64{0, -0.5, 1.0001, 0.00005, 0.12345, 1e-10, 1e-11} {
		cases = append(cases, validationCase{name: fmt.Sprintf("discount %v", discount), overrides: map[string]any{"receivable_discount": discount}, key: discountKey, field: "receivable_discount"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.rawBody
			if body == "" {
				body = thirdPartySiteBody(t, tc.overrides)
			}
			_, result := thirdPartySiteCall[any](t, http.MethodPost, "/api/third_party_site/", body, nil, CreateThirdPartySite)
			assert.False(t, result.Success)
			assert.Equal(t, tc.key, result.MessageKey)
			assert.Equal(t, tc.field, result.Field)
			var count int64
			require.NoError(t, db.Model(&model.ThirdPartySite{}).Count(&count).Error)
			assert.EqualValues(t, 1, count)
		})
	}
}

func TestThirdPartySiteCreateNormalizesAndHidesApiKey(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	raw, result := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{
			"name":                "  Alpha  ",
			"base_url":            "  https://Example.com/newapi//  ",
			"api_key":             "  remote-access-token  ",
			"receivable_discount": 0.3,
		}), nil, CreateThirdPartySite)
	require.True(t, result.Success, result.Message)
	assert.Equal(t, "Alpha", result.Data.Name)
	assert.Equal(t, "https://Example.com/newapi", result.Data.BaseURL)
	assert.Equal(t, 0.3, result.Data.ReceivableDiscount)
	assert.Equal(t, 7, result.Data.RemoteUserID)
	assert.Positive(t, result.Data.CreatedTime)
	assert.Equal(t, result.Data.CreatedTime, result.Data.UpdatedTime)
	assert.NotContains(t, raw, "api_key")
	assert.NotContains(t, raw, "remote-access-token")
	var stored model.ThirdPartySite
	require.NoError(t, db.First(&stored, result.Data.Id).Error)
	assert.Equal(t, "remote-access-token", stored.ApiKey)
	assert.Equal(t, 0.3, stored.ReceivableDiscount)

	for _, overrides := range []map[string]any{
		{"name": strings.Repeat("站", 128)},
		{"name": "Beta", "receivable_discount": 0.0001},
		{"name": "Gamma", "receivable_discount": 1},
		{"name": "Zeta", "base_url": "https://example.com/" + strings.Repeat("a", 1004)},
		{"name": "Eta", "api_key": strings.Repeat("k", 4096)},
	} {
		_, r := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
			thirdPartySiteBody(t, overrides), nil, CreateThirdPartySite)
		assert.True(t, r.Success, r.Message)
	}

	_, rounded := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"name": "Delta", "receivable_discount": 0.30000000000000004}), nil, CreateThirdPartySite)
	require.True(t, rounded.Success, rounded.Message)
	assert.Equal(t, 0.3, rounded.Data.ReceivableDiscount)
	var storedRounded model.ThirdPartySite
	require.NoError(t, db.First(&storedRounded, rounded.Data.Id).Error)
	assert.Equal(t, 0.3, storedRounded.ReceivableDiscount)

	_, plainHTTP := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"name": "Epsilon", "base_url": "http://10.0.0.5:3000/"}), nil, CreateThirdPartySite)
	require.True(t, plainHTTP.Success, plainHTTP.Message)
	var storedHTTP model.ThirdPartySite
	require.NoError(t, db.First(&storedHTTP, plainHTTP.Data.Id).Error)
	assert.Equal(t, "http://10.0.0.5:3000", storedHTTP.BaseURL)
}

func TestThirdPartySiteListPagesNewestFirstWithoutApiKey(t *testing.T) {
	setupThirdPartySiteTest(t)
	for _, name := range []string{"S1", "S2", "S3"} {
		_, created := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
			thirdPartySiteBody(t, map[string]any{"name": name}), nil, CreateThirdPartySite)
		require.True(t, created.Success, created.Message)
	}
	raw, page := thirdPartySiteCall[thirdPartySitePage](t, http.MethodGet, "/api/third_party_site/?p=1&page_size=2", "", nil, GetThirdPartySites)
	require.True(t, page.Success, page.Message)
	assert.Equal(t, 3, page.Data.Total)
	assert.Equal(t, 1, page.Data.Page)
	assert.Equal(t, 2, page.Data.PageSize)
	assert.Equal(t, []string{"S3", "S2"}, lo.Map(page.Data.Items, func(s model.ThirdPartySite, _ int) string { return s.Name }))
	assert.NotContains(t, raw, "api_key")
	assert.NotContains(t, raw, "remote-access-token")

	_, second := thirdPartySiteCall[thirdPartySitePage](t, http.MethodGet, "/api/third_party_site/?p=2&page_size=2", "", nil, GetThirdPartySites)
	require.True(t, second.Success, second.Message)
	assert.Equal(t, []string{"S1"}, lo.Map(second.Data.Items, func(s model.ThirdPartySite, _ int) string { return s.Name }))
}

func TestThirdPartySiteWritesKeepApiKeyOutOfDebugSQLLog(t *testing.T) {
	setupThirdPartySiteTest(t)
	var sqlLog bytes.Buffer
	previous := model.DB
	model.DB = model.DB.Session(&gorm.Session{Logger: logger.New(log.New(&sqlLog, "", 0),
		logger.Config{LogLevel: logger.Info, ParameterizedQueries: false})})
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.Create(&model.ThirdPartySite{Name: "Control", Type: model.ThirdPartySiteTypeNewAPI,
		BaseURL: "https://control.example.com", RemoteUserID: 1, ApiKey: "control-probe-key", ReceivableDiscount: 1}).Error)
	require.Contains(t, sqlLog.String(), "control-probe-key") // 对照组：证明日志器确实会打印参数值
	_, created := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"api_key": "create-probe-key"}), nil, CreateThirdPartySite)
	require.True(t, created.Success, created.Message)
	assert.NotContains(t, sqlLog.String(), "create-probe-key")

	_, updated := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPut, fmt.Sprintf("/api/third_party_site/%d", created.Data.Id),
		thirdPartySiteBody(t, map[string]any{"api_key": "update-probe-key"}),
		gin.Params{{Key: "id", Value: strconv.Itoa(created.Data.Id)}}, UpdateThirdPartySite)
	require.True(t, updated.Success, updated.Message)
	assert.NotContains(t, sqlLog.String(), "update-probe-key")
}

func TestThirdPartySiteUpdate(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	_, alpha := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, nil), nil, CreateThirdPartySite)
	require.True(t, alpha.Success, alpha.Message)
	_, beta := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"name": "Beta"}), nil, CreateThirdPartySite)
	require.True(t, beta.Success, beta.Message)

	id := alpha.Data.Id
	target := fmt.Sprintf("/api/third_party_site/%d", id)
	params := gin.Params{{Key: "id", Value: strconv.Itoa(id)}}
	update := func(overrides map[string]any) (string, thirdPartySiteResult[model.ThirdPartySite]) {
		return thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPut, target, thirdPartySiteBody(t, overrides), params, UpdateThirdPartySite)
	}
	stored := func() model.ThirdPartySite {
		var site model.ThirdPartySite
		require.NoError(t, db.First(&site, id).Error)
		return site
	}

	for _, tc := range []struct {
		apiKey   any
		discount float64
	}{{nil, 0.5}, {"", 0.6}, {"   ", 0.7}} {
		raw, r := update(map[string]any{"api_key": tc.apiKey, "receivable_discount": tc.discount})
		require.True(t, r.Success, r.Message)
		assert.NotContains(t, raw, "api_key")
		site := stored()
		assert.Equal(t, "remote-access-token", site.ApiKey)
		assert.Equal(t, tc.discount, site.ReceivableDiscount)
	}

	for range 2 {
		_, r := update(map[string]any{"api_key": " new-key "})
		require.True(t, r.Success, r.Message)
		assert.Equal(t, "new-key", stored().ApiKey)
	}

	_, renamed := update(map[string]any{"name": "ALPHA"})
	require.True(t, renamed.Success, renamed.Message)
	assert.Equal(t, "ALPHA", stored().Name)

	_, moved := update(map[string]any{"base_url": "https://alpha2.example.com/v1/", "remote_user_id": 8})
	require.True(t, moved.Success, moved.Message)
	movedSite := stored()
	assert.Equal(t, "https://alpha2.example.com/v1", movedSite.BaseURL)
	assert.Equal(t, 8, movedSite.RemoteUserID)

	_, duplicate := update(map[string]any{"name": " beta "})
	assert.False(t, duplicate.Success)
	assert.Equal(t, "A site with this name already exists", duplicate.MessageKey)
	assert.Equal(t, "name", duplicate.Field)

	_, badURL := update(map[string]any{"base_url": "ftp://example.com"})
	assert.False(t, badURL.Success)
	assert.Equal(t, "base_url", badURL.Field)

	_, missing := thirdPartySiteCall[any](t, http.MethodPut, "/api/third_party_site/999999", thirdPartySiteBody(t, nil),
		gin.Params{{Key: "id", Value: "999999"}}, UpdateThirdPartySite)
	assert.False(t, missing.Success)
	assert.Equal(t, "Site does not exist", missing.MessageKey)

	for _, badID := range []string{"abc", "0"} {
		_, r := thirdPartySiteCall[any](t, http.MethodPut, "/api/third_party_site/"+badID, thirdPartySiteBody(t, nil),
			gin.Params{{Key: "id", Value: badID}}, UpdateThirdPartySite)
		assert.False(t, r.Success)
		assert.Equal(t, "Invalid ID", r.MessageKey)
	}
}

// 分组去掉首尾空格保存，编辑时提交空串即清空；分组列表只列未删除站点的非空分组，去重后按字节升序。
func TestThirdPartySiteGroup(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	create := func(name string, group any) model.ThirdPartySite {
		t.Helper()
		_, result := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
			thirdPartySiteBody(t, map[string]any{"name": name, "group": group}), nil, CreateThirdPartySite)
		require.True(t, result.Success, result.Message)
		return result.Data
	}
	storedGroup := func(id int) string {
		t.Helper()
		var site model.ThirdPartySite
		require.NoError(t, db.Unscoped().First(&site, id).Error)
		return site.Group
	}
	listGroups := func() (string, thirdPartySiteResult[[]string]) {
		return thirdPartySiteCall[[]string](t, http.MethodGet, "/api/third_party_site/groups", "", nil, GetThirdPartySiteGroups)
	}

	raw, empty := listGroups()
	require.True(t, empty.Success, empty.Message)
	assert.Contains(t, raw, `"data":[]`)

	east := create("East", "  华东  ")
	assert.Equal(t, "华东", east.Group)
	assert.Equal(t, "华东", storedGroup(east.Id))
	none := create("None", nil)
	assert.Empty(t, storedGroup(none.Id))
	longest := create("Longest", strings.Repeat("组", 64))
	assert.Equal(t, strings.Repeat("组", 64), storedGroup(longest.Id))

	target := fmt.Sprintf("/api/third_party_site/%d", east.Id)
	params := gin.Params{{Key: "id", Value: strconv.Itoa(east.Id)}}
	update := func(group any) thirdPartySiteResult[model.ThirdPartySite] {
		_, result := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPut, target,
			thirdPartySiteBody(t, map[string]any{"name": "East", "group": group}), params, UpdateThirdPartySite)
		return result
	}
	moved := update("华南")
	require.True(t, moved.Success, moved.Message)
	assert.Equal(t, "华南", storedGroup(east.Id))
	rejected := update("华南,华北")
	assert.False(t, rejected.Success)
	assert.Equal(t, "group", rejected.Field)
	assert.Equal(t, "华南", storedGroup(east.Id))
	cleared := update("")
	require.True(t, cleared.Success, cleared.Message)
	assert.Empty(t, storedGroup(east.Id))

	create("A", "华东")
	create("B", "华南")
	create("C", "华东")
	gone := create("Gone", "已删除的分组")
	require.NoError(t, model.DeleteThirdPartySite(gone.Id))
	_, groups := listGroups()
	require.True(t, groups.Success, groups.Message)
	assert.Equal(t, []string{"华东", "华南", strings.Repeat("组", 64)}, groups.Data)
}

func TestThirdPartySiteBillStartDate(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	beijingNow := time.Now().In(model.ReceivableBillLocation)
	day := func(years, days int) int { return model.ReceivableBillDate(beijingNow.AddDate(years, 0, days)) }
	storedStart := func(id int) int {
		var site model.ThirdPartySite
		require.NoError(t, db.First(&site, id).Error)
		return site.BillStartDate
	}

	// 新建：不传或传 0 从北京时间今天开始；传了就用传的，最早一年前的今天，最晚今天
	for _, tc := range []struct {
		name      string
		startDate any
		want      int
	}{
		{"Omitted", nil, day(0, 0)},
		{"Zero", 0, day(0, 0)},
		{"Today", day(0, 0), day(0, 0)},
		{"Yesterday", day(0, -1), day(0, -1)},
		{"YearAgo", day(-1, 0), day(-1, 0)},
	} {
		_, created := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
			thirdPartySiteBody(t, map[string]any{"name": tc.name, "bill_start_date": tc.startDate}), nil, CreateThirdPartySite)
		require.True(t, created.Success, created.Message)
		assert.Equal(t, tc.want, created.Data.BillStartDate, tc.name)
		assert.Equal(t, tc.want, storedStart(created.Data.Id), tc.name)
	}

	_, site := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"name": "Edited", "bill_start_date": day(0, -3)}), nil, CreateThirdPartySite)
	require.True(t, site.Success, site.Message)
	update := func(startDate any) thirdPartySiteResult[model.ThirdPartySite] {
		_, updated := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPut, fmt.Sprintf("/api/third_party_site/%d", site.Data.Id),
			thirdPartySiteBody(t, map[string]any{"name": "Edited", "api_key": nil, "bill_start_date": startDate}),
			gin.Params{{Key: "id", Value: strconv.Itoa(site.Data.Id)}}, UpdateThirdPartySite)
		return updated
	}

	// 编辑：不传或传 0 不改
	for _, startDate := range []any{nil, 0} {
		kept := update(startDate)
		require.True(t, kept.Success, kept.Message)
		assert.Equal(t, day(0, -3), kept.Data.BillStartDate)
		assert.Equal(t, day(0, -3), storedStart(site.Data.Id))
	}

	moved := update(day(0, -10))
	require.True(t, moved.Success, moved.Message)
	assert.Equal(t, day(0, -10), storedStart(site.Data.Id))

	future := update(day(0, 1))
	assert.False(t, future.Success)
	assert.Equal(t, "Bill start date cannot be later than today", future.MessageKey)
	assert.Equal(t, "bill_start_date", future.Field)
	assert.Equal(t, day(0, -10), storedStart(site.Data.Id))

	// 已经早于一年前的开始日期原样提交可以保存，换成另一个早于一年前的日期不行
	require.NoError(t, db.Model(&model.ThirdPartySite{}).Where("id = ?", site.Data.Id).Update("bill_start_date", day(-2, 0)).Error)
	unchanged := update(day(-2, 0))
	require.True(t, unchanged.Success, unchanged.Message)
	assert.Equal(t, day(-2, 0), storedStart(site.Data.Id))
	tooEarly := update(day(-2, 1))
	assert.False(t, tooEarly.Success)
	assert.Equal(t, "Bill start date cannot be earlier than one year ago", tooEarly.MessageKey)
	assert.Equal(t, "bill_start_date", tooEarly.Field)
	assert.Equal(t, day(-2, 0), storedStart(site.Data.Id))
}

func TestThirdPartySiteRemoteUserRole(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	storedRole := func(id int) string {
		var site model.ThirdPartySite
		require.NoError(t, db.First(&site, id).Error)
		return site.RemoteUserRole
	}
	create := func(overrides map[string]any) thirdPartySiteResult[model.ThirdPartySite] {
		_, r := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
			thirdPartySiteBody(t, overrides), nil, CreateThirdPartySite)
		return r
	}

	// 不传角色：新建为管理员
	admin := create(map[string]any{"name": "Admin"})
	require.True(t, admin.Success, admin.Message)
	assert.Equal(t, model.ThirdPartySiteRoleAdmin, admin.Data.RemoteUserRole)
	assert.Equal(t, model.ThirdPartySiteRoleAdmin, storedRole(admin.Data.Id))
	assert.False(t, admin.Data.IsCommonUser())

	// 传 common
	common1 := create(map[string]any{"name": "Common", "remote_user_role": "common"})
	require.True(t, common1.Success, common1.Message)
	assert.Equal(t, model.ThirdPartySiteRoleCommon, common1.Data.RemoteUserRole)
	assert.Equal(t, model.ThirdPartySiteRoleCommon, storedRole(common1.Data.Id))
	assert.True(t, common1.Data.IsCommonUser())

	// 非法值：字段错误，不建站点
	for _, role := range []string{"root", "Admin", " common"} {
		r := create(map[string]any{"name": "Bad", "remote_user_role": role})
		assert.False(t, r.Success, role)
		assert.Equal(t, "Unsupported user role", r.MessageKey, role)
		assert.Equal(t, "remote_user_role", r.Field, role)
	}
	var count int64
	require.NoError(t, db.Model(&model.ThirdPartySite{}).Where("name = ?", "Bad").Count(&count).Error)
	assert.Zero(t, count)

	// 编辑：不带角色保持不变，传 admin 改为 admin，非法值被拒绝
	id := common1.Data.Id
	update := func(overrides map[string]any) thirdPartySiteResult[model.ThirdPartySite] {
		body := map[string]any{"name": "Common", "api_key": nil}
		for k, v := range overrides {
			body[k] = v
		}
		_, r := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPut, fmt.Sprintf("/api/third_party_site/%d", id),
			thirdPartySiteBody(t, body), gin.Params{{Key: "id", Value: strconv.Itoa(id)}}, UpdateThirdPartySite)
		return r
	}
	kept := update(nil)
	require.True(t, kept.Success, kept.Message)
	assert.Equal(t, model.ThirdPartySiteRoleCommon, kept.Data.RemoteUserRole)
	assert.Equal(t, model.ThirdPartySiteRoleCommon, storedRole(id))
	bad := update(map[string]any{"remote_user_role": "root"})
	assert.False(t, bad.Success)
	assert.Equal(t, "remote_user_role", bad.Field)
	assert.Equal(t, model.ThirdPartySiteRoleCommon, storedRole(id))
	changed := update(map[string]any{"remote_user_role": "admin"})
	require.True(t, changed.Success, changed.Message)
	assert.Equal(t, model.ThirdPartySiteRoleAdmin, storedRole(id))

	// 列表每项都带 remote_user_role
	raw, page := thirdPartySiteCall[thirdPartySitePage](t, http.MethodGet, "/api/third_party_site/?p=1&page_size=10", "", nil, GetThirdPartySites)
	require.True(t, page.Success, page.Message)
	require.Len(t, page.Data.Items, 2)
	assert.Equal(t, 2, strings.Count(raw, `"remote_user_role":"`))
	for _, item := range page.Data.Items {
		assert.Equal(t, model.ThirdPartySiteRoleAdmin, item.RemoteUserRole)
	}
}

func TestThirdPartySiteDelete(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	_, created := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, nil), nil, CreateThirdPartySite)
	require.True(t, created.Success, created.Message)
	id := created.Data.Id
	target := fmt.Sprintf("/api/third_party_site/%d", id)
	params := gin.Params{{Key: "id", Value: strconv.Itoa(id)}}

	_, deleted := thirdPartySiteCall[any](t, http.MethodDelete, target, "", params, DeleteThirdPartySite)
	require.True(t, deleted.Success, deleted.Message)
	_, page := thirdPartySiteCall[thirdPartySitePage](t, http.MethodGet, "/api/third_party_site/", "", nil, GetThirdPartySites)
	require.True(t, page.Success, page.Message)
	assert.Equal(t, 0, page.Data.Total)

	var stored model.ThirdPartySite
	require.NoError(t, db.Unscoped().First(&stored, id).Error)
	assert.True(t, stored.DeletedAt.Valid)
	assert.Empty(t, stored.ApiKey)
	assert.Equal(t, "Alpha", stored.Name)

	_, again := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, nil), nil, CreateThirdPartySite)
	assert.True(t, again.Success, again.Message)

	_, deletedTwice := thirdPartySiteCall[any](t, http.MethodDelete, target, "", params, DeleteThirdPartySite)
	assert.False(t, deletedTwice.Success)
	assert.Equal(t, "Site does not exist", deletedTwice.MessageKey)
	_, edited := thirdPartySiteCall[any](t, http.MethodPut, target, thirdPartySiteBody(t, nil), params, UpdateThirdPartySite)
	assert.False(t, edited.Success)
	assert.Equal(t, "Site does not exist", edited.MessageKey)

	for _, badID := range []string{"abc", "0"} {
		_, r := thirdPartySiteCall[any](t, http.MethodDelete, "/api/third_party_site/"+badID, "", gin.Params{{Key: "id", Value: badID}}, DeleteThirdPartySite)
		assert.False(t, r.Success)
		assert.Equal(t, "Invalid ID", r.MessageKey)
	}
}

// 禁用、启用接口：状态变化、重复操作、恢复日期校验、站点不存在。
func TestThirdPartySiteDisableEnable(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	beijingNow := time.Now().In(model.ReceivableBillLocation)
	startDate := model.ReceivableBillDate(beijingNow.AddDate(0, 0, -10))
	raw, created := thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, "/api/third_party_site/",
		thirdPartySiteBody(t, map[string]any{"bill_start_date": startDate}), nil, CreateThirdPartySite)
	require.True(t, created.Success, raw)
	handlers := map[string]gin.HandlerFunc{"disable": DisableThirdPartySite, "enable": EnableThirdPartySite}
	call := func(id int, action, body string) (string, thirdPartySiteResult[model.ThirdPartySite]) {
		return thirdPartySiteCall[model.ThirdPartySite](t, http.MethodPost, fmt.Sprintf("/api/third_party_site/%d/%s", id, action),
			body, gin.Params{{Key: "id", Value: strconv.Itoa(id)}}, handlers[action])
	}
	storedDisabledAt := func() int64 {
		var site model.ThirdPartySite
		require.NoError(t, db.First(&site, created.Data.Id).Error)
		return site.DisabledAt
	}
	dateBody := func(date int) string { return fmt.Sprintf(`{"recover_from_date":%d}`, date) }

	raw, disabled := call(created.Data.Id, "disable", "")
	require.True(t, disabled.Success, raw)
	assert.NotZero(t, disabled.Data.DisabledAt)
	assert.Equal(t, disabled.Data.DisabledAt, storedDisabledAt())
	assert.NotContains(t, raw, "remote-access-token")

	// 重复禁用：成功，首次的禁用时间不变
	require.NoError(t, db.Model(&model.ThirdPartySite{}).Where("id = ?", created.Data.Id).Update("disabled_at", 1000).Error)
	_, again := call(created.Data.Id, "disable", "")
	require.True(t, again.Success)
	assert.Equal(t, int64(1000), storedDisabledAt())

	// 恢复日期不合法：字段错误，站点仍是禁用
	for _, tc := range []struct{ body, key string }{
		{`{}`, "Recovery start date must be a valid date"},
		{dateBody(20261332), "Recovery start date must be a valid date"},
		{dateBody(model.ReceivableBillDate(beijingNow.AddDate(0, 0, 1))), "Recovery start date cannot be later than today"},
		{dateBody(model.ReceivableBillDate(beijingNow.AddDate(0, 0, -11))), "Recovery start date cannot be earlier than the bill start date"},
	} {
		_, result := call(created.Data.Id, "enable", tc.body)
		assert.False(t, result.Success, tc.body)
		assert.Equal(t, tc.key, result.MessageKey, tc.body)
		assert.Equal(t, "recover_from_date", result.Field, tc.body)
	}
	_, broken := call(created.Data.Id, "enable", "{")
	assert.Equal(t, "Invalid parameters", broken.MessageKey)
	assert.Equal(t, int64(1000), storedDisabledAt())

	// 恢复日期等于账单开始日期：通过（边界包含）
	raw, enabled := call(created.Data.Id, "enable", dateBody(startDate))
	require.True(t, enabled.Success, raw)
	assert.Zero(t, enabled.Data.DisabledAt)
	assert.Zero(t, storedDisabledAt())

	// 已启用再启用：不校验日期，直接成功
	_, repeated := call(created.Data.Id, "enable", `{}`)
	assert.True(t, repeated.Success)

	for _, action := range []string{"disable", "enable"} {
		_, missing := call(9999, action, dateBody(startDate))
		assert.False(t, missing.Success)
		assert.Equal(t, "Site does not exist", missing.MessageKey)
	}

	raw, _ = thirdPartySiteCall[thirdPartySitePage](t, http.MethodGet, "/api/third_party_site/?p=1&page_size=10", "", nil, GetThirdPartySites)
	assert.Contains(t, raw, `"disabled_at":0`)
}

// 服务器在 UTC、北京已是第二天凌晨时，"今天"按北京日期算；账单开始日期为 0 的旧站点不做下限校验。
func TestThirdPartySiteEnableUsesBeijingToday(t *testing.T) {
	db := setupThirdPartySiteTest(t)
	site := channelPushSeedSite(t, db, "enable-beijing") // bill_start_date 为 0
	now := time.Unix(1795365000, 0).UTC()                // 2026-11-22T16:30Z，即北京 11-23 00:30
	disable := func() {
		_, err := model.DisableThirdPartySite(site.Id, now)
		require.NoError(t, err)
	}

	disable()
	_, err := model.EnableThirdPartySite(site.Id, 20261124, now)
	var fieldErr *model.ThirdPartySiteFieldError
	require.ErrorAs(t, err, &fieldErr)
	assert.Equal(t, "Recovery start date cannot be later than today", fieldErr.Message)
	enabled, err := model.EnableThirdPartySite(site.Id, 20261123, now)
	require.NoError(t, err)
	assert.Zero(t, enabled.DisabledAt)

	disable()
	enabled, err = model.EnableThirdPartySite(site.Id, 20250101, now)
	require.NoError(t, err)
	assert.Zero(t, enabled.DisabledAt)
}
