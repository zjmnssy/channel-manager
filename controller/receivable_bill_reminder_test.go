package controller

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupReceivableBillReminderTest(t *testing.T) (*gorm.DB, *model.ThirdPartySite) {
	t.Helper()
	db := setupThirdPartySiteTest(t)
	// Any send renders its text, so the bundle has to be loaded.
	require.NoError(t, i18n.Init())
	require.NoError(t, db.AutoMigrate(&model.ReceivableBillReminder{}, &model.WecomRobot{}, &model.AuditLog{}))
	clearReminders := func() {
		for _, table := range []any{&model.ReceivableBillReminder{}, &model.WecomRobot{}, &model.AuditLog{}} {
			require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
		}
	}
	clearReminders()
	t.Cleanup(clearReminders)
	// The log throttle of a broken cursor is process-wide and keyed by reminder id, which
	// starts over with every fixture, so a second run in the same process would find its line
	// already spent.
	service.ForgetReminderIssueLogs()
	// Sending a reminder is real from here on, so no test may reach a mail server.
	previousEmail := service.ReminderEmailOptions
	t.Cleanup(func() { service.ReminderEmailOptions = previousEmail })
	service.ReminderEmailOptions.Send = func(string, string, string) error {
		return common.NewMessage("SMTP server is not configured")
	}
	site := &model.ThirdPartySite{Name: "site-a", Type: model.ThirdPartySiteTypeNewAPI, BaseURL: "https://a.example.com", RemoteUserID: 1, ApiKey: "k"}
	require.NoError(t, db.Create(site).Error)
	return db, site
}

func validReminderInput(siteID int) model.ReceivableBillReminderInput {
	return model.ReceivableBillReminderInput{
		Name: "Reminder", SiteId: siteID, AmountEnabled: true, AmountThreshold: "1000",
		EmailRecipients: []string{"ops@example.com"},
	}
}

func TestReminderThresholdParsing(t *testing.T) {
	for raw, want := range map[string]int64{"1000": 500000000, "0.01": 5000, "1000.00": 500000000, " 100000000 ": 50000000000000} {
		quota, err := model.ParseReminderThreshold(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, quota, raw)
	}
	for _, raw := range []string{"", "0", "-1", "abc", "1.234", "100000001"} {
		_, err := model.ParseReminderThreshold(raw)
		var fieldErr *model.ReceivableBillReminderFieldError
		require.ErrorAs(t, err, &fieldErr, raw)
		assert.Equal(t, "amount_threshold", fieldErr.Field, raw)
	}
}

func TestReminderValidation(t *testing.T) {
	_, site := setupReceivableBillReminderTest(t)
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, model.ReceivableBillLocation)
	build := func(mutate func(*model.ReceivableBillReminderInput)) model.ReceivableBillReminderInput {
		input := validReminderInput(site.Id)
		mutate(&input)
		return input
	}
	cyclic := func(in *model.ReceivableBillReminderInput) {
		in.AmountEnabled, in.CycleEnabled, in.CycleType, in.CycleDays = false, true, model.ReminderCycleWeek, []int{1}
	}
	manyEmails := make([]string, model.ReminderEmailMaxRecipients+1)
	for i := range manyEmails {
		manyEmails[i] = strings.Repeat("a", i+1) + "@example.com"
	}

	for name, tc := range map[string]struct {
		mutate func(*model.ReceivableBillReminderInput)
		field  string
	}{
		"name empty":         {func(in *model.ReceivableBillReminderInput) { in.Name = "  " }, "name"},
		"name too long":      {func(in *model.ReceivableBillReminderInput) { in.Name = strings.Repeat("名", 65) }, "name"},
		"site missing":       {func(in *model.ReceivableBillReminderInput) { in.SiteId = site.Id + 999 }, "site_id"},
		"both off":           {func(in *model.ReceivableBillReminderInput) { in.AmountEnabled = false }, "amount_enabled"},
		"threshold empty":    {func(in *model.ReceivableBillReminderInput) { in.AmountThreshold = "" }, "amount_threshold"},
		"threshold zero":     {func(in *model.ReceivableBillReminderInput) { in.AmountThreshold = "0" }, "amount_threshold"},
		"cycle type invalid": {func(in *model.ReceivableBillReminderInput) { cyclic(in); in.CycleType = "day" }, "cycle_type"},
		"cycle days empty":   {func(in *model.ReceivableBillReminderInput) { cyclic(in); in.CycleDays = nil }, "cycle_days"},
		"week day 0":         {func(in *model.ReceivableBillReminderInput) { cyclic(in); in.CycleDays = []int{0} }, "cycle_days"},
		"week day 8":         {func(in *model.ReceivableBillReminderInput) { cyclic(in); in.CycleDays = []int{8} }, "cycle_days"},
		"month day 0": {func(in *model.ReceivableBillReminderInput) {
			cyclic(in)
			in.CycleType, in.CycleDays = model.ReminderCycleMonth, []int{0}
		}, "cycle_days"},
		"month day 32": {func(in *model.ReceivableBillReminderInput) {
			cyclic(in)
			in.CycleType, in.CycleDays = model.ReminderCycleMonth, []int{32}
		}, "cycle_days"},
		"combine mode missing": {func(in *model.ReceivableBillReminderInput) { cyclic(in); in.AmountEnabled = true }, "combine_mode"},
		"no channel":           {func(in *model.ReceivableBillReminderInput) { in.EmailRecipients = nil }, "email_recipients"},
		"email invalid":        {func(in *model.ReceivableBillReminderInput) { in.EmailRecipients = []string{"not-an-email"} }, "email_recipients"},
		"too many emails":      {func(in *model.ReceivableBillReminderInput) { in.EmailRecipients = manyEmails }, "email_recipients"},
		"robot missing":        {func(in *model.ReceivableBillReminderInput) { in.WecomRobotIds = []int{4242} }, "wecom_robot_ids"},
	} {
		_, err := model.CreateReceivableBillReminder(build(tc.mutate), now)
		var fieldErr *model.ReceivableBillReminderFieldError
		if assert.ErrorAs(t, err, &fieldErr, name) {
			assert.Equal(t, tc.field, fieldErr.Field, name)
		}
	}

	// A deleted site is rejected like a missing one.
	deleted := &model.ThirdPartySite{Name: "site-b", Type: model.ThirdPartySiteTypeNewAPI, BaseURL: "https://b.example.com", RemoteUserID: 1, ApiKey: "k"}
	require.NoError(t, model.DB.Create(deleted).Error)
	require.NoError(t, model.DB.Delete(deleted).Error)
	_, err := model.CreateReceivableBillReminder(build(func(in *model.ReceivableBillReminderInput) { in.SiteId = deleted.Id }), now)
	var fieldErr *model.ReceivableBillReminderFieldError
	require.ErrorAs(t, err, &fieldErr)
	assert.Equal(t, "site_id", fieldErr.Field)

	// Days are de-duplicated and sorted; a single reminder type stores concurrent.
	created, err := model.CreateReceivableBillReminder(build(func(in *model.ReceivableBillReminderInput) {
		cyclic(in)
		in.CycleType, in.CycleDays, in.CombineMode = model.ReminderCycleMonth, []int{31, 1, 15, 1}, model.ReminderModeExclusive
	}), now)
	require.NoError(t, err)
	days, err := created.CycleDayList()
	require.NoError(t, err)
	assert.Equal(t, []int{1, 15, 31}, days)
	assert.Equal(t, model.ReminderModeConcurrent, created.CombineMode)

	// Both types on keep the chosen mode.
	both, err := model.CreateReceivableBillReminder(build(func(in *model.ReceivableBillReminderInput) {
		in.CycleEnabled, in.CycleType, in.CycleDays, in.CombineMode = true, model.ReminderCycleWeek, []int{7, 1}, model.ReminderModeExclusive
	}), now)
	require.NoError(t, err)
	assert.Equal(t, model.ReminderModeExclusive, both.CombineMode)
}

func TestReminderCRUD(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	now := time.Date(2026, 12, 1, 10, 30, 45, 0, model.ReceivableBillLocation)
	robotA := createWecomRobot(t, "First", "wecom-first-key-0001", "zh-CN", true)
	robotB := createWecomRobot(t, "Second", "wecom-second-key-0001", "zh-CN", true)
	input := validReminderInput(site.Id)
	input.Name = "  Daily  "
	input.EmailRecipients = []string{"Ops <ops@example.com>", "dev@example.com"}
	input.WecomRobotIds = []int{robotB.Id, robotA.Id, robotB.Id}

	created, err := model.CreateReceivableBillReminder(input, now)
	require.NoError(t, err)
	assert.Equal(t, "Daily", created.Name)
	assert.True(t, created.Enabled, "enabled defaults to true")
	assert.Equal(t, int64(500000000), created.AmountThresholdQuota)
	assert.Equal(t, now.Truncate(time.Hour).Unix(), created.AmountFromHour)
	assert.Zero(t, created.CycleEnd)

	got, err := model.GetReceivableBillReminder(created.Id)
	require.NoError(t, err)
	emails, err := got.EmailList()
	require.NoError(t, err)
	assert.Equal(t, []string{"ops@example.com", "dev@example.com"}, emails)
	robots, err := got.WecomRobotIdList()
	require.NoError(t, err)
	assert.Equal(t, []int{robotB.Id, robotA.Id}, robots)
	days, err := got.CycleDayList()
	require.NoError(t, err)
	assert.Empty(t, days)

	disabled := false
	input.Enabled = &disabled
	second, err := model.CreateReceivableBillReminder(input, now)
	require.NoError(t, err)
	assert.False(t, second.Enabled)
	var stored model.ReceivableBillReminder
	require.NoError(t, db.First(&stored, second.Id).Error)
	assert.False(t, stored.Enabled)

	list, err := model.ListReceivableBillReminders()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, created.Id, list[0].Id)

	deletedRow, err := model.DeleteReceivableBillReminder(created.Id)
	require.NoError(t, err)
	assert.Equal(t, created.Id, deletedRow.Id)
	_, err = model.GetReceivableBillReminder(created.Id)
	assert.ErrorIs(t, err, model.ErrReceivableBillReminderNotFound)
	_, err = model.DeleteReceivableBillReminder(created.Id)
	assert.ErrorIs(t, err, model.ErrReceivableBillReminderNotFound)
}

func reminderCall[T any](t *testing.T, method, target, body string, id int, handler gin.HandlerFunc) (wecomRobotResult[T], string) {
	t.Helper()
	var params gin.Params
	if id > 0 {
		params = gin.Params{{Key: "id", Value: strconv.Itoa(id)}}
	}
	return wecomRobotCall[T](t, method, target, body, params, handler)
}

func TestReminderEndpoints(t *testing.T) {
	_, site := setupReceivableBillReminderTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	base := "/api/receivable_bill/reminders"
	body := `{"name":"  Weekly ","site_id":` + strconv.Itoa(site.Id) + `,"amount_enabled":true,"amount_threshold":"1000.5",` +
		`"cycle_enabled":true,"cycle_type":"week","cycle_days":[3,1],"combine_mode":"exclusive",` +
		`"email_recipients":["Ops <ops@example.com>"],"wecom_robot_ids":[` + strconv.Itoa(robot.Id) + `]}`

	created, raw := reminderCall[reminderView](t, http.MethodPost, base, body, 0, CreateReceivableBillReminder)
	require.True(t, created.Success, raw)
	assert.Equal(t, "Weekly", created.Data.Name)
	assert.Equal(t, "site-a", created.Data.SiteName)
	assert.False(t, created.Data.SiteDeleted)
	assert.Equal(t, "1000.5", created.Data.AmountThreshold)
	assert.Equal(t, []int{1, 3}, created.Data.CycleDays)
	assert.Equal(t, []string{"ops@example.com"}, created.Data.EmailRecipients)
	assert.Equal(t, []int{robot.Id}, created.Data.WecomRobotIds)
	assert.True(t, created.Data.Enabled)
	// A new reminder counts from the current hour, so its total starts at zero.
	require.NotNil(t, created.Data.AmountProgress)
	assert.Equal(t, int64(0), created.Data.AmountProgress.Quota)
	assert.Equal(t, "0.000000", created.Data.AmountProgress.Amount)
	assert.Equal(t, created.Data.AmountFromHour, created.Data.AmountProgress.FromHour)
	id := created.Data.Id

	// The list returns the full recipients.
	list, raw := reminderCall[[]reminderView](t, http.MethodGet, base, "", 0, GetReceivableBillReminders)
	require.True(t, list.Success, raw)
	require.Len(t, list.Data, 1)
	assert.Equal(t, []string{"ops@example.com"}, list.Data[0].EmailRecipients)
	assert.Contains(t, raw, "ops@example.com")

	// Field errors name the field; a broken body is invalid parameters.
	bad, raw := reminderCall[any](t, http.MethodPost, base, `{"name":"x","site_id":`+strconv.Itoa(site.Id+999)+`,"amount_enabled":true,"amount_threshold":"1","email_recipients":["a@example.com"]}`, 0, CreateReceivableBillReminder)
	assert.False(t, bad.Success, raw)
	assert.Equal(t, "site_id", bad.Field)
	bad, _ = reminderCall[any](t, http.MethodPost, base, `{"name":"x"`, 0, CreateReceivableBillReminder)
	assert.Equal(t, "Invalid parameters", bad.MessageKey)

	// Update renames and ignores a changed site_id.
	update := `{"name":"Renamed","site_id":` + strconv.Itoa(site.Id+5) + `,"amount_enabled":true,"amount_threshold":"2","email_recipients":["new@example.com"]}`
	updated, raw := reminderCall[reminderView](t, http.MethodPut, base+"/1", update, id, UpdateReceivableBillReminder)
	require.True(t, updated.Success, raw)
	assert.Equal(t, "Renamed", updated.Data.Name)
	assert.Equal(t, site.Id, updated.Data.SiteId)
	assert.False(t, updated.Data.CycleEnabled)
	assert.Equal(t, "2", updated.Data.AmountThreshold)
	assert.Equal(t, []string{"new@example.com"}, updated.Data.EmailRecipients)
	assert.Empty(t, updated.Data.WecomRobotIds)
	bad, _ = reminderCall[any](t, http.MethodPut, base+"/1", `{"name":""}`, id, UpdateReceivableBillReminder)
	assert.Equal(t, "name", bad.Field)

	// Once the site is deleted the list keeps its name and marks it, and the reminder can no
	// longer be edited, like it can no longer be tested; switching and deleting it still work.
	require.NoError(t, model.DB.Delete(site).Error)
	list, _ = reminderCall[[]reminderView](t, http.MethodGet, base, "", 0, GetReceivableBillReminders)
	require.Len(t, list.Data, 1)
	assert.Equal(t, "site-a", list.Data[0].SiteName)
	assert.True(t, list.Data[0].SiteDeleted)
	refused, raw := reminderCall[any](t, http.MethodPut, base+"/1", strings.Replace(update, "Renamed", "Orphan", 1), id, UpdateReceivableBillReminder)
	assert.False(t, refused.Success, raw)
	assert.Equal(t, "The site has been deleted", refused.MessageKey)
	assert.Empty(t, refused.Field)
	assert.Equal(t, "Renamed", storedReminder(t, model.DB, id).Name, "a refused edit changes nothing")

	// Enabled switch.
	off, raw := reminderCall[reminderView](t, http.MethodPost, base+"/1/enabled", `{"enabled":false}`, id, SetReceivableBillReminderEnabled)
	require.True(t, off.Success, raw)
	assert.False(t, off.Data.Enabled)
	on, _ := reminderCall[reminderView](t, http.MethodPost, base+"/1/enabled", `{"enabled":true}`, id, SetReceivableBillReminderEnabled)
	assert.True(t, on.Data.Enabled)
	bad, _ = reminderCall[any](t, http.MethodPost, base+"/1/enabled", `{}`, id, SetReceivableBillReminderEnabled)
	assert.Equal(t, "Invalid parameters", bad.MessageKey)

	// A test send is refused for a reminder whose site has been deleted.
	refused, raw = reminderCall[any](t, http.MethodPost, base+"/1/test", "", id, SendReceivableBillReminderTest)
	assert.False(t, refused.Success, raw)
	assert.Equal(t, "The site has been deleted", refused.MessageKey)

	// Delete, then every id-based call reports a missing reminder.
	deleted, _ := reminderCall[any](t, http.MethodDelete, base+"/1", "", id, DeleteReceivableBillReminder)
	assert.True(t, deleted.Success)
	for name, call := range map[string]func() wecomRobotResult[any]{
		"update": func() wecomRobotResult[any] {
			r, _ := reminderCall[any](t, http.MethodPut, base+"/1", update, id, UpdateReceivableBillReminder)
			return r
		},
		"delete": func() wecomRobotResult[any] {
			r, _ := reminderCall[any](t, http.MethodDelete, base+"/1", "", id, DeleteReceivableBillReminder)
			return r
		},
		"enabled": func() wecomRobotResult[any] {
			r, _ := reminderCall[any](t, http.MethodPost, base+"/1/enabled", `{"enabled":true}`, id, SetReceivableBillReminderEnabled)
			return r
		},
		"test": func() wecomRobotResult[any] {
			r, _ := reminderCall[any](t, http.MethodPost, base+"/1/test", "", id, SendReceivableBillReminderTest)
			return r
		},
	} {
		result := call()
		assert.False(t, result.Success, name)
		assert.Equal(t, "Reminder does not exist", result.MessageKey, name)
	}
	invalidID, _ := reminderCall[any](t, http.MethodDelete, base+"/abc", "", 0, DeleteReceivableBillReminder)
	assert.Equal(t, "Invalid ID", invalidID.MessageKey)
}

func TestReminderAudit(t *testing.T) {
	_, site := setupReceivableBillReminderTest(t)
	base := "/api/receivable_bill/reminders"
	siteID := strconv.Itoa(site.Id)
	body := `{"name":"Audited","site_id":` + siteID + `,"amount_enabled":true,"amount_threshold":"10","email_recipients":["secret@example.com","other@example.com"]}`

	created, raw := reminderCall[reminderView](t, http.MethodPost, base, body, 0, CreateReceivableBillReminder)
	require.True(t, created.Success, raw)
	id := created.Data.Id
	reminderCall[any](t, http.MethodPut, base+"/1", strings.Replace(body, "Audited", "Audited2", 1), id, UpdateReceivableBillReminder)
	reminderCall[any](t, http.MethodPost, base+"/1/enabled", `{"enabled":false}`, id, SetReceivableBillReminderEnabled)
	reminderCall[any](t, http.MethodPost, base+"/1/test", "", id, SendReceivableBillReminderTest)
	reminderCall[any](t, http.MethodDelete, base+"/1", "", id, DeleteReceivableBillReminder)
	// A failed attempt is logged too.
	reminderCall[any](t, http.MethodPost, base, strings.Replace(body, `"site_id":`+siteID, `"site_id":99999`, 1), 0, CreateReceivableBillReminder)

	var logs []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action LIKE ?", "receivable_bill_reminder.%").Order("id").Find(&logs).Error)
	require.Len(t, logs, 6)
	var actions []string
	for _, log := range logs {
		actions = append(actions, log.Action)
		require.NotNil(t, log.Other.Op)
		params, err := common.Marshal(log.Other.Op.Params)
		require.NoError(t, err)
		assert.NotContains(t, string(params), "@", log.Action)
		assert.NotContains(t, log.Content, "@", log.Action)
		if log.Success {
			var values map[string]any
			require.NoError(t, common.Unmarshal(params, &values))
			assert.EqualValues(t, id, values["reminder_id"], log.Action)
			assert.Contains(t, values["name"], "Audited", log.Action)
			assert.EqualValues(t, site.Id, values["site_id"], log.Action)
		}
	}
	assert.Equal(t, []string{
		"receivable_bill_reminder.create", "receivable_bill_reminder.update", "receivable_bill_reminder.set_enabled",
		"receivable_bill_reminder.test", "receivable_bill_reminder.delete", "receivable_bill_reminder.create",
	}, actions)
	assert.Equal(t, "Created bill reminder #"+strconv.Itoa(id), logs[0].Content)
	assert.True(t, logs[3].Success, "a test send reporting failed channels is still a successful request")
	assert.False(t, logs[5].Success)
}

func TestCycleBoundaries(t *testing.T) {
	bj := func(y int, m time.Month, d, h int) time.Time {
		return time.Date(y, m, d, h, 0, 0, 0, model.ReceivableBillLocation)
	}
	for name, tc := range map[string]struct {
		cycleType string
		days      []int
		at        time.Time
		want      time.Time
		ok        bool
	}{
		"week, before the boundary day":    {model.ReminderCycleWeek, []int{1, 4}, bj(2026, 12, 2, 10), bj(2026, 11, 30, 0), true},
		"week, on the boundary day":        {model.ReminderCycleWeek, []int{1, 4}, bj(2026, 12, 3, 10), bj(2026, 12, 3, 0), true},
		"week, sunday is 7":                {model.ReminderCycleWeek, []int{7}, bj(2026, 12, 2, 0), bj(2026, 11, 29, 0), true},
		"month":                            {model.ReminderCycleMonth, []int{1, 15}, bj(2026, 12, 20, 9), bj(2026, 12, 15, 0), true},
		"month, day 31 falls to month end": {model.ReminderCycleMonth, []int{31}, bj(2026, 2, 20, 0), bj(2026, 1, 31, 0), true},
		"month, day 31 in february":        {model.ReminderCycleMonth, []int{31}, bj(2026, 3, 5, 0), bj(2026, 2, 28, 0), true},
		"month, 30 and 31 share one day":   {model.ReminderCycleMonth, []int{30, 31}, bj(2026, 2, 28, 12), bj(2026, 2, 28, 0), true},
		"month, day after the shared one":  {model.ReminderCycleMonth, []int{30, 31}, bj(2026, 3, 1, 12), bj(2026, 2, 28, 0), true},
		"utc instant is read in beijing":   {model.ReminderCycleWeek, []int{1}, time.Date(2026, 11, 29, 17, 0, 0, 0, time.UTC), bj(2026, 11, 30, 0), true},
		"empty days":                       {model.ReminderCycleWeek, nil, bj(2026, 12, 2, 0), time.Time{}, false},
		"invalid cycle type":               {"year", []int{1}, bj(2026, 12, 2, 0), time.Time{}, false},
	} {
		got, ok := model.ReminderCycleBoundaryAtOrBefore(tc.cycleType, tc.days, tc.at)
		assert.Equal(t, tc.ok, ok, name)
		if tc.ok {
			assert.True(t, tc.want.Equal(got), "%s: want %s got %s", name, tc.want, got)
		}
	}
}

func TestAmountAccrualStopsAtGap(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, model.ReceivableBillLocation) // latest hour is 09:00
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, model.ReceivableBillLocation).Unix()
	hourAt := func(i int64) int64 { return base + i*3600 }
	addHours := func(status map[int64]string) {
		require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.ReceivableBillHour{}).Error)
		for i, s := range status {
			require.NoError(t, db.Create(&model.ReceivableBillHour{SiteId: site.Id, BillHour: hourAt(i), Quota: 100, Status: s}).Error)
		}
	}

	addHours(map[int64]string{0: "success", 1: "success", 2: "success", 3: model.ReceivableBillStatusRetrying, 4: "success"})
	got, err := service.AccrueReminderAmount(site.Id, hourAt(0), now)
	require.NoError(t, err)
	assert.Equal(t, service.ReminderAmountAccrual{Quota: 300, FromHour: hourAt(0), CheckedEnd: hourAt(3), Complete: false}, got)

	// a failed hour and a missing hour are gaps too, and a gap on the first hour accrues nothing
	addHours(map[int64]string{0: model.ReceivableBillStatusFailed, 1: "success"})
	got, err = service.AccrueReminderAmount(site.Id, hourAt(0), now)
	require.NoError(t, err)
	assert.Equal(t, service.ReminderAmountAccrual{Quota: 0, FromHour: hourAt(0), CheckedEnd: hourAt(0), Complete: false}, got)
	addHours(map[int64]string{0: "success", 2: "success"})
	got, err = service.AccrueReminderAmount(site.Id, hourAt(0), now)
	require.NoError(t, err)
	assert.Equal(t, service.ReminderAmountAccrual{Quota: 100, FromHour: hourAt(0), CheckedEnd: hourAt(1), Complete: false}, got)

	// every hour up to 09:00 succeeded: the bound is the hour after it
	all := map[int64]string{}
	for i := range int64(10) {
		all[i] = "success"
	}
	all[10] = "success" // 10:00 is after the bound and must not count
	addHours(all)
	got, err = service.AccrueReminderAmount(site.Id, hourAt(2), now)
	require.NoError(t, err)
	assert.Equal(t, service.ReminderAmountAccrual{Quota: 800, FromHour: hourAt(2), CheckedEnd: hourAt(10), Complete: true}, got)

	// nothing after fromHour: no quota, and the hours up to the bound are a gap
	addHours(map[int64]string{0: "success"})
	got, err = service.AccrueReminderAmount(site.Id, hourAt(1), now)
	require.NoError(t, err)
	assert.Equal(t, service.ReminderAmountAccrual{Quota: 0, FromHour: hourAt(1), CheckedEnd: hourAt(1), Complete: false}, got)
}

func TestReminderCycleBillsReady(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, model.ReceivableBillLocation) }
	setBills := func(status map[int]string) {
		require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.ReceivableBill{}).Error)
		for d, s := range status {
			require.NoError(t, db.Create(&model.ReceivableBill{SiteId: site.Id, BillDate: 20261100 + d, Quota: int64(d), Status: s}).Error)
		}
	}
	ok, failed, retrying := "success", model.ReceivableBillStatusFailed, model.ReceivableBillStatusRetrying

	setBills(map[int]string{23: ok, 24: ok, 25: ok})
	ready, _, missing, err := service.ReminderCycleBills(site.Id, day(23), day(26))
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Empty(t, missing)

	// The days listed and the days named missing come from the same read, so between them they
	// cover the period once: a retrying day is in the second list only.
	setBills(map[int]string{23: ok, 24: retrying, 25: ok})
	ready, days, missing, err := service.ReminderCycleBills(site.Id, day(23), day(26))
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Equal(t, []int{20261124}, missing)
	assert.Equal(t, []service.ReminderDayAmount{{Date: 20261123, Quota: 23}, {Date: 20261125, Quota: 25}}, days)

	setBills(map[int]string{23: ok, 24: failed, 25: ok})
	ready, _, missing, err = service.ReminderCycleBills(site.Id, day(23), day(26))
	require.NoError(t, err)
	assert.True(t, ready, "a failed bill has a result, it is not waited for")
	assert.Equal(t, []int{20261124}, missing)

	setBills(map[int]string{23: ok, 25: ok})
	ready, _, missing, err = service.ReminderCycleBills(site.Id, day(23), day(26))
	require.NoError(t, err)
	assert.False(t, ready, "a day with no bill row has not been generated yet")
	assert.Equal(t, []int{20261124}, missing)

	// days before the site's bill start date never get a bill
	require.NoError(t, db.Model(site).Update("bill_start_date", 20261124).Error)
	setBills(map[int]string{24: ok, 25: ok})
	ready, _, missing, err = service.ReminderCycleBills(site.Id, day(22), day(26))
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Empty(t, missing)
}

func reminderTime(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, model.ReceivableBillLocation)
}

func TestReminderCreateSetsCycleEnd(t *testing.T) {
	_, site := setupReceivableBillReminderTest(t)
	now := reminderTime(12, 1, 10, 30) // Tuesday

	weekly := validReminderInput(site.Id)
	weekly.CycleEnabled, weekly.CycleType, weekly.CycleDays = true, model.ReminderCycleWeek, []int{1}
	weekly.CombineMode = model.ReminderModeConcurrent
	created, err := model.CreateReceivableBillReminder(weekly, now)
	require.NoError(t, err)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), created.CycleEnd, "latest Monday before Tuesday 1 December")

	monthly := validReminderInput(site.Id)
	monthly.CycleEnabled, monthly.CycleType, monthly.CycleDays = true, model.ReminderCycleMonth, []int{1}
	monthly.CombineMode = model.ReminderModeConcurrent
	created, err = model.CreateReceivableBillReminder(monthly, now)
	require.NoError(t, err)
	assert.Equal(t, reminderTime(12, 1, 0, 0).Unix(), created.CycleEnd, "the midnight starting today counts")

	created, err = model.CreateReceivableBillReminder(validReminderInput(site.Id), now)
	require.NoError(t, err)
	assert.Zero(t, created.CycleEnd, "no cycle reminder means no cycle cursor")
}

func TestReminderCursorResetOnUpdate(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	created, err := model.CreateReceivableBillReminder(validReminderInput(site.Id), reminderTime(12, 1, 10, 30))
	require.NoError(t, err)
	require.Zero(t, created.CycleEnd)
	require.Equal(t, reminderTime(12, 1, 10, 0).Unix(), created.AmountFromHour)

	input := validReminderInput(site.Id)
	update := func(at time.Time) *model.ReceivableBillReminder {
		t.Helper()
		got, err := model.UpdateReceivableBillReminder(created.Id, input, at)
		require.NoError(t, err)
		return got
	}
	markSent := func() {
		t.Helper()
		require.NoError(t, db.Model(&model.ReceivableBillReminder{}).Where("id = ?", created.Id).Update("amount_sent_in_cycle", true).Error)
	}

	// cycle reminder off -> on: cycle_end must become a real boundary, never 0, or the
	// next scan sends a [1970, B) bill
	markSent()
	input.CycleEnabled, input.CycleType, input.CycleDays = true, model.ReminderCycleWeek, []int{1}
	input.CombineMode = model.ReminderModeConcurrent
	got := update(reminderTime(12, 3, 15, 20)) // Thursday
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.Equal(t, reminderTime(12, 1, 10, 0).Unix(), got.AmountFromHour, "amount cursor untouched")
	assert.False(t, got.AmountSentInCycle)

	// cycle days changed while the cycle reminder stays on: nothing moves, so the next notice
	// starts where the last one ended (TestReminderScheduleChangeNeitherRepeatsNorSkips sends it)
	markSent()
	input.CycleDays = []int{4}
	got = update(reminderTime(12, 3, 18, 0))
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.Equal(t, reminderTime(12, 1, 10, 0).Unix(), got.AmountFromHour)
	assert.True(t, got.AmountSentInCycle)

	// cycle type changed: nothing moves either
	input.CycleType, input.CycleDays = model.ReminderCycleMonth, []int{5}
	got = update(reminderTime(12, 6, 9, 0))
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	input.CycleType, input.CycleDays = model.ReminderCycleWeek, []int{4}
	got = update(reminderTime(12, 6, 9, 0))
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.True(t, got.AmountSentInCycle)

	// threshold changed
	input.AmountThreshold = "2000"
	got = update(reminderTime(12, 7, 9, 10))
	assert.Equal(t, reminderTime(12, 7, 9, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.True(t, got.AmountSentInCycle, "a new threshold does not clear the sent flag")

	// name and channels only: nothing moves
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	input.Name = "Renamed"
	input.EmailRecipients = []string{"other@example.com"}
	input.WecomRobotIds = []int{robot.Id}
	got = update(reminderTime(12, 8, 11, 0))
	assert.Equal(t, "Renamed", got.Name)
	assert.Equal(t, reminderTime(12, 7, 9, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.True(t, got.AmountSentInCycle)

	// combine mode changed: only the sent flag clears
	input.CombineMode = model.ReminderModeExclusive
	got = update(reminderTime(12, 8, 12, 0))
	assert.Equal(t, model.ReminderModeExclusive, got.CombineMode)
	assert.False(t, got.AmountSentInCycle)
	assert.Equal(t, reminderTime(12, 7, 9, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)

	// cycle reminder turned off: cycle_end stays
	input.CycleEnabled, input.CycleType, input.CycleDays = false, "", nil
	got = update(reminderTime(12, 9, 8, 0))
	assert.False(t, got.CycleEnabled)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.Equal(t, reminderTime(12, 7, 9, 0).Unix(), got.AmountFromHour)

	// amount reminder turned off keeps the cursor; the cycle reminder turned on again skips the
	// reminder day that passed while it was off (TestReminderCycleEndNeverMovesBack covers the
	// other way round)
	input.AmountEnabled, input.AmountThreshold = false, ""
	input.CycleEnabled, input.CycleType, input.CycleDays = true, model.ReminderCycleWeek, []int{4}
	got = update(reminderTime(12, 9, 8, 0))
	assert.Equal(t, reminderTime(12, 7, 9, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(12, 3, 0, 0).Unix(), got.CycleEnd)
	input.AmountEnabled, input.AmountThreshold = true, "2000"
	got = update(reminderTime(12, 10, 16, 45))
	assert.Equal(t, reminderTime(12, 10, 16, 0).Unix(), got.AmountFromHour)

	// cursors of 0 left by an older version are repaired on the next save, whatever it changes
	require.NoError(t, db.Model(&model.ReceivableBillReminder{}).Where("id = ?", created.Id).
		Updates(map[string]any{"cycle_end": 0, "amount_from_hour": 0}).Error)
	got = update(reminderTime(12, 11, 9, 30)) // Friday: the latest Thursday is 10 December
	assert.Equal(t, reminderTime(12, 10, 0, 0).Unix(), got.CycleEnd)
	assert.Equal(t, reminderTime(12, 11, 9, 0).Unix(), got.AmountFromHour)
}

func TestReminderEnableResetsCursors(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	input := validReminderInput(site.Id)
	input.CycleEnabled, input.CycleType, input.CycleDays = true, model.ReminderCycleWeek, []int{1}
	input.CombineMode = model.ReminderModeConcurrent
	created, err := model.CreateReceivableBillReminder(input, reminderTime(12, 1, 10, 30))
	require.NoError(t, err)

	staleFrom, staleEnd := reminderTime(11, 20, 8, 0).Unix(), reminderTime(11, 23, 0, 0).Unix()
	setCursors := func(id int) {
		t.Helper()
		require.NoError(t, db.Model(&model.ReceivableBillReminder{}).Where("id = ?", id).Updates(map[string]any{
			"amount_from_hour": staleFrom, "cycle_end": staleEnd, "amount_sent_in_cycle": true,
		}).Error)
	}
	setCursors(created.Id)

	// enabled -> disabled: nothing moves
	got, err := model.SetReceivableBillReminderEnabled(created.Id, false, reminderTime(12, 2, 9, 0))
	require.NoError(t, err)
	assert.False(t, got.Enabled)
	assert.Equal(t, staleFrom, got.AmountFromHour)
	assert.Equal(t, staleEnd, got.CycleEnd)
	assert.True(t, got.AmountSentInCycle)

	// disabled -> enabled: cursors restart like a new reminder
	got, err = model.SetReceivableBillReminderEnabled(created.Id, true, reminderTime(12, 3, 15, 20))
	require.NoError(t, err)
	assert.True(t, got.Enabled)
	assert.Equal(t, reminderTime(12, 3, 15, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.False(t, got.AmountSentInCycle)

	// enabled -> enabled: nothing moves
	setCursors(created.Id)
	got, err = model.SetReceivableBillReminderEnabled(created.Id, true, reminderTime(12, 4, 9, 0))
	require.NoError(t, err)
	assert.Equal(t, staleFrom, got.AmountFromHour)
	assert.Equal(t, staleEnd, got.CycleEnd)
	assert.True(t, got.AmountSentInCycle)

	// cycle reminder off: re-enabling restarts the amount cursor but leaves cycle_end
	amountOnly, err := model.CreateReceivableBillReminder(validReminderInput(site.Id), reminderTime(12, 1, 10, 30))
	require.NoError(t, err)
	setCursors(amountOnly.Id)
	_, err = model.SetReceivableBillReminderEnabled(amountOnly.Id, false, reminderTime(12, 2, 9, 0))
	require.NoError(t, err)
	got, err = model.SetReceivableBillReminderEnabled(amountOnly.Id, true, reminderTime(12, 3, 15, 20))
	require.NoError(t, err)
	assert.Equal(t, reminderTime(12, 3, 15, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, staleEnd, got.CycleEnd)
	assert.False(t, got.AmountSentInCycle)

	_, err = model.SetReceivableBillReminderEnabled(created.Id+999, true, reminderTime(12, 3, 15, 20))
	assert.ErrorIs(t, err, model.ErrReceivableBillReminderNotFound)
}

// 禁用站点的提醒不发；列表标出站点已禁用；启用站点时，已开启的提醒按"重新开启"的做法从现在起算，
// 关闭的提醒不动；禁用前累计的金额和错过的周期都不会在启用后触发。
func TestReminderDisabledSite(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30)                             // 周期通知 9 点后才发；这一刻金额与周期都已满足，不跳过就会发
	addReminderHours(t, db, site.Id, reminderTime(12, 1, 0, 0), 7) // 12-01 00:00–06:00，共 $7，阈值 7
	active := createScanReminder(t, db, bothReminderInput(site.Id, model.ReminderModeConcurrent), now, map[string]any{
		"cycle_end": reminderTime(11, 23, 0, 0).Unix(), "amount_from_hour": reminderTime(12, 1, 0, 0).Unix(),
		"amount_sent_in_cycle": true})
	staleFrom := reminderTime(11, 20, 8, 0).Unix()
	paused := createScanReminder(t, db, validReminderInput(site.Id), now, map[string]any{"enabled": false, "amount_from_hour": staleFrom})
	_, err := model.DisableThirdPartySite(site.Id, now)
	require.NoError(t, err)

	service.RunReceivableBillReminderScan(context.Background(), now)
	assert.Empty(t, sentEmails())
	assert.Empty(t, storedReminder(t, db, active.Id).LastNotifyKind)

	list, raw := reminderCall[[]reminderView](t, http.MethodGet, "/api/receivable_bill/reminders", "", 0, GetReceivableBillReminders)
	require.True(t, list.Success, raw)
	require.Len(t, list.Data, 2)
	for _, view := range list.Data {
		assert.True(t, view.SiteDisabled)
		assert.False(t, view.SiteDeleted)
	}

	enabledAt := reminderTime(12, 3, 15, 20)
	_, err = model.EnableThirdPartySite(site.Id, 20261201, enabledAt)
	require.NoError(t, err)
	got := storedReminder(t, db, active.Id)
	assert.Equal(t, reminderTime(12, 3, 15, 0).Unix(), got.AmountFromHour)
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	assert.False(t, got.AmountSentInCycle)
	assert.Equal(t, staleFrom, storedReminder(t, db, paused.Id).AmountFromHour)

	service.RunReceivableBillReminderScan(context.Background(), enabledAt)
	assert.Empty(t, sentEmails())
}

// TestReminderCycleEndNeverMovesBack covers the two saves that start the cycle cursor over,
// enabling the reminder again and turning its cycle reminder on again: they skip the reminder
// days that passed meanwhile, but never go back before the boundary handled last, which would
// send the days of the last notice a second time. Here the schedule moved from Friday to
// Monday, so the latest Monday comes before the Friday already handled.
func TestReminderCycleEndNeverMovesBack(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	cycleInput := func(amount bool, days []int) model.ReceivableBillReminderInput {
		input := cycleReminderInput(site.Id, days)
		if amount {
			input.AmountEnabled, input.AmountThreshold, input.CombineMode = true, "1000", model.ReminderModeConcurrent
		}
		return input
	}

	// Every Friday, handled up to Friday 27 November; moved to Monday on Saturday the 28th,
	// disabled, and enabled again on Sunday the 29th, when the latest Monday is the 23rd.
	reenabled := createScanReminder(t, db, cycleInput(false, []int{5}), reminderTime(11, 27, 10, 0), nil)
	require.Equal(t, reminderTime(11, 27, 0, 0).Unix(), reenabled.CycleEnd)
	_, err := model.UpdateReceivableBillReminder(reenabled.Id, cycleInput(false, []int{1}), reminderTime(11, 28, 10, 0))
	require.NoError(t, err)
	_, err = model.SetReceivableBillReminderEnabled(reenabled.Id, false, reminderTime(11, 28, 11, 0))
	require.NoError(t, err)
	got, err := model.SetReceivableBillReminderEnabled(reenabled.Id, true, reminderTime(11, 29, 10, 0))
	require.NoError(t, err)
	assert.Equal(t, reminderTime(11, 27, 0, 0).Unix(), got.CycleEnd)

	// The same with the cycle reminder turned off on the 28th and on again, on Mondays, on the 29th.
	turnedOn := createScanReminder(t, db, cycleInput(true, []int{5}), reminderTime(11, 27, 10, 0), nil)
	require.Equal(t, reminderTime(11, 27, 0, 0).Unix(), turnedOn.CycleEnd)
	amountOnly := validReminderInput(site.Id)
	_, err = model.UpdateReceivableBillReminder(turnedOn.Id, amountOnly, reminderTime(11, 28, 10, 0))
	require.NoError(t, err)
	got, err = model.UpdateReceivableBillReminder(turnedOn.Id, cycleInput(true, []int{1}), reminderTime(11, 29, 10, 0))
	require.NoError(t, err)
	assert.True(t, got.CycleEnabled)
	assert.Equal(t, reminderTime(11, 27, 0, 0).Unix(), got.CycleEnd)
}

// TestReminderRejectsDeletedRobot covers saving a reminder from a dialog whose robot list is
// older than a deletion: the deleted robot must not come back into the reminder.
func TestReminderRejectsDeletedRobot(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	now := reminderTime(12, 1, 10, 30)
	kept := createWecomRobot(t, "Kept", "wecom-kept-key-0001", "zh-CN", true)
	gone := createWecomRobot(t, "Gone", "wecom-gone-key-0001", "zh-CN", true)
	input := validReminderInput(site.Id)
	input.WecomRobotIds = []int{kept.Id}
	reminder, err := model.CreateReceivableBillReminder(input, now)
	require.NoError(t, err)
	_, _, err = model.DeleteWecomRobot(gone.Id)
	require.NoError(t, err)

	input.WecomRobotIds = []int{kept.Id, gone.Id}
	for name, save := range map[string]func() error{
		"create": func() error {
			_, err := model.CreateReceivableBillReminder(input, now)
			return err
		},
		"update": func() error {
			_, err := model.UpdateReceivableBillReminder(reminder.Id, input, now)
			return err
		},
	} {
		var fieldErr *model.ReceivableBillReminderFieldError
		require.ErrorAs(t, save(), &fieldErr, name)
		assert.Equal(t, "wecom_robot_ids", fieldErr.Field, name)
		assert.Equal(t, "Robot is invalid", fieldErr.Message, name)
	}
	var count int64
	require.NoError(t, db.Model(&model.ReceivableBillReminder{}).Count(&count).Error)
	assert.Equal(t, int64(1), count, "the refused create stored nothing")
	stored := storedReminder(t, db, reminder.Id)
	ids, err := stored.WecomRobotIdList()
	require.NoError(t, err)
	assert.Equal(t, []int{kept.Id}, ids, "the refused update changed nothing")

	// The console gets the field and its message key.
	body := `{"name":"x","amount_enabled":true,"amount_threshold":"1","wecom_robot_ids":[` + strconv.Itoa(gone.Id) + `]}`
	result, raw := reminderCall[any](t, http.MethodPut, "/api/receivable_bill/reminders/"+strconv.Itoa(reminder.Id), body, reminder.Id, UpdateReceivableBillReminder)
	assert.False(t, result.Success, raw)
	assert.Equal(t, "wecom_robot_ids", result.Field)
	assert.Equal(t, "Robot is invalid", result.MessageKey)
}

func TestReminderContentEscaping(t *testing.T) {
	require.NoError(t, i18n.Init())
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, model.ReceivableBillLocation)
	to := from.AddDate(0, 0, 7)
	days := []service.ReminderDayAmount{{Date: 20261201, Quota: 500000}}
	dirty := "a\x00b\u2028c\u2029d\ne"

	for name, msg := range map[string]service.ReminderMessage{
		"amount": service.BuildAmountReminderMessage(dirty, from, to, 500000, 500000, 500000),
		"cycle":  service.BuildCycleReminderMessage(dirty, from, to, days, nil),
	} {
		for field, text := range map[string]string{"subject": msg.Subject, "html": msg.HTML, "markdown": msg.Markdown} {
			assert.NotContains(t, text, "\x00", name+" "+field)
			assert.NotContains(t, text, "\u2028", name+" "+field)
			assert.NotContains(t, text, "\u2029", name+" "+field)
			assert.Contains(t, text, "abcde", name+" "+field)
		}
		assert.True(t, strings.HasPrefix(msg.Markdown, "**【账单提醒】abcde"), name)
		firstLine, _, _ := strings.Cut(msg.Markdown, "\n")
		assert.True(t, strings.HasSuffix(firstLine, "**"), name+" 标题行独立成行")
	}

	htmlMsg := service.BuildCycleReminderMessage("<b>x</b>", from, to, days, nil)
	assert.Contains(t, htmlMsg.HTML, "&lt;b&gt;x&lt;/b&gt;")
	assert.NotContains(t, htmlMsg.HTML, "<b>")
	amountMsg := service.BuildAmountReminderMessage("<b>x</b>", from, to, 1, 1, 500000)
	assert.Contains(t, amountMsg.HTML, "&lt;b&gt;x&lt;/b&gt;")
	assert.NotContains(t, amountMsg.HTML, "<b>")

	md := service.BuildCycleReminderMessage("*s_i*te`#", from, to, days, nil)
	assert.True(t, strings.HasPrefix(md.Markdown, "**【账单提醒】*s_i*te`# 2026-12-01 ~ 2026-12-07 账单**\n"))
	assert.Equal(t, "ab", service.SanitizeReminderText("a\tb"))
}

func TestCycleReminderContent(t *testing.T) {
	require.NoError(t, i18n.Init())
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, model.ReceivableBillLocation)
	to := from.AddDate(0, 0, 7)
	days := []service.ReminderDayAmount{
		{Date: 20261201, Quota: 500000},
		{Date: 20261202, Quota: 250000},
		{Date: 20261203, Quota: 1},
	}
	msg := service.BuildCycleReminderMessage("站点甲", from, to, days, nil)

	assert.Equal(t, "【账单提醒】站点甲 2026-12-01 ~ 2026-12-07 账单", msg.Subject)
	// 合计 = 1 + 0.5 + 0.000002 = 1.500002，在第一条明细之前
	for name, text := range map[string]string{"markdown": msg.Markdown, "html": msg.HTML} {
		total := strings.Index(text, "$1.500002")
		firstDay := strings.Index(text, "2026-12-01</td>")
		if name == "markdown" {
			firstDay = strings.Index(text, "> 2026-12-01：")
		}
		require.GreaterOrEqual(t, total, 0, name)
		require.GreaterOrEqual(t, firstDay, 0, name)
		assert.Less(t, total, firstDay, name+" 合计要在明细之前")
		assert.Contains(t, text, "$1.000000", name)
		assert.Contains(t, text, "$0.500000", name)
		assert.Contains(t, text, "$0.000002", name)
		assert.Contains(t, text, "账单区间", name)
		assert.NotContains(t, text, "统计区间", name)
		assert.Contains(t, text, "2026-12-01 ~ 2026-12-07", name)
		assert.NotContains(t, text, "未同步成功", name)
	}
	assert.Contains(t, msg.HTML, "<table>")

	many := make([]service.ReminderDayAmount, 70)
	for i := range many {
		many[i] = service.ReminderDayAmount{Date: 20260101 + i, Quota: 500000}
	}
	long := service.BuildCycleReminderMessage("s", from, from.AddDate(0, 0, 70), many, nil)
	assert.Contains(t, long.Markdown, "共 70 天，此处省略明细")
	assert.Contains(t, long.HTML, "共 70 天，此处省略明细")
	assert.Contains(t, long.Markdown, "$70.000000")
	assert.Equal(t, 0, strings.Count(long.Markdown, "> 2026-"), "超过 62 天不列明细")

	exact := service.BuildCycleReminderMessage("s", from, from.AddDate(0, 0, 62), many[:62], nil)
	assert.Equal(t, 62, strings.Count(exact.Markdown, "> 2026-01"), "62 天全部列出")
	assert.NotContains(t, exact.Markdown, "此处省略明细")
	rowsAt63 := service.BuildCycleReminderMessage("s", from, from.AddDate(0, 0, 63), many[:63], nil)
	assert.Contains(t, rowsAt63.Markdown, "共 63 天，此处省略明细")

	withMissing := service.BuildCycleReminderMessage("s", from, to, days[:1], []int{20261204, 20261205})
	for name, text := range map[string]string{"markdown": withMissing.Markdown, "html": withMissing.HTML} {
		assert.Contains(t, text, "以下日期未同步成功，未计入合计：2026-12-04、2026-12-05", name)
	}
	assert.Less(t, strings.Index(withMissing.Markdown, "2026-12-04"), strings.Index(withMissing.Markdown, "> 2026-12-01："), "未同步日期说明在明细之前")
}

func TestAmountReminderContent(t *testing.T) {
	require.NoError(t, i18n.Init())
	from := time.Date(2026, 12, 1, 10, 0, 0, 0, model.ReceivableBillLocation)
	to := time.Date(2026, 12, 3, 15, 0, 0, 0, model.ReceivableBillLocation)
	// 阈值 $1000 = 500000000 额度；累计 $1000.5 + 0.000002
	msg := service.BuildAmountReminderMessage("站点甲", from, to, 500250001, 500000000, 500000)

	assert.Equal(t, "【账单提醒】站点甲 累计消费已达 $1000.00", msg.Subject)
	for name, text := range map[string]string{"markdown": msg.Markdown, "html": msg.HTML} {
		assert.Contains(t, text, "站点甲", name)
		assert.Contains(t, text, "2026-12-01 10:00 ~ 2026-12-03 15:00", name)
		assert.Contains(t, text, "$1000.500002", name)
		assert.Contains(t, text, "$1000.00", name)
		assert.NotContains(t, text, "$1000.000000", name)
	}
	assert.Equal(t, "**【账单提醒】站点甲 累计消费已达 $1000.00**\n"+
		"> 站点名称：站点甲\n"+
		"> 统计区间：2026-12-01 10:00 ~ 2026-12-03 15:00\n"+
		"> 累计金额(折前)：$1000.500002\n"+
		"> 提醒阈值：$1000.00", msg.Markdown)
}

func TestWecomSyncSendReusesRetryRules(t *testing.T) {
	db := setupWecomRobotTest(t)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	_, calls := wecomFakeServer(t, func(call int, _ map[string]any) (int, string) {
		switch call {
		case 1:
			return http.StatusOK, `{"errcode":-1}` // system busy, retried
		case 3:
			return http.StatusOK, `{"errcode":93000}` // permanent, not retried
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})
	markdown := func(content string) service.WecomMessage {
		return service.WecomMessage{Type: service.WecomMessageMarkdown, Content: content}
	}

	require.Nil(t, service.SendWecomRobotMessageSync(robot, markdown("retried")))
	assert.Len(t, calls(), 2, "a retryable failure is sent again")
	assert.Equal(t, model.WecomRobotSendSuccess, storedWecomRobot(t, db, robot.Id).LastSendStatus)

	failure := service.SendWecomRobotMessageSync(robot, markdown("gone"))
	require.NotNil(t, failure)
	assert.Equal(t, "The robot address is invalid, or the robot has been removed from the group chat", failure.Key)
	assert.Len(t, calls(), 3, "a permanent failure is not retried")
	stored := storedWecomRobot(t, db, robot.Id)
	assert.Equal(t, model.WecomRobotSendFailed, stored.LastSendStatus)
	assert.Contains(t, stored.LastError, "The robot address is invalid")

	require.Nil(t, service.SendWecomRobotMessageSync(robot, markdown(strings.Repeat("x", 5000))))
	sent := calls()
	require.Len(t, sent, 4)
	assert.LessOrEqual(t, len(sent[3].Content), 4096, "the content is cut to what WeCom accepts")
	assert.True(t, strings.HasSuffix(sent[3].Content, "…"))

	disabled := createWecomRobot(t, "Off", "wecom-off-key-0001", "zh-CN", false)
	failure = service.SendWecomRobotMessageSync(disabled, markdown("silent"))
	require.NotNil(t, failure)
	assert.Equal(t, "The robot is disabled", failure.Key)
	assert.Len(t, calls(), 4, "a disabled robot gets no request")
	assert.Empty(t, storedWecomRobot(t, db, disabled.Id).LastSendStatus, "a disabled robot keeps its last send")
}

func TestReminderEmailTimeout(t *testing.T) {
	previous := service.ReminderEmailOptions
	t.Cleanup(func() { service.ReminderEmailOptions = previous })

	service.ReminderEmailOptions.Timeout = 50 * time.Millisecond
	service.ReminderEmailOptions.Send = func(string, string, string) error {
		time.Sleep(5 * time.Second)
		return nil
	}
	failure := service.SendReminderEmail([]string{"a@example.com"}, "subject", "<p>body</p>")
	require.NotNil(t, failure)
	assert.Equal(t, "The email server did not answer in time", failure.Key)

	var got reminderSentEmail
	service.ReminderEmailOptions.Timeout = 10 * time.Second
	service.ReminderEmailOptions.Send = func(subject, receiver, content string) error {
		got = reminderSentEmail{subject, receiver, content}
		return nil
	}
	require.Nil(t, service.SendReminderEmail([]string{"a@example.com", "b@example.com"}, "subject", "<p>body</p>"))
	assert.Equal(t, reminderSentEmail{"subject", "a@example.com;b@example.com", "<p>body</p>"}, got)

	service.ReminderEmailOptions.Send = func(string, string, string) error {
		return common.NewMessage("SMTP server is not configured")
	}
	failure = service.SendReminderEmail([]string{"a@example.com"}, "subject", "<p>body</p>")
	require.NotNil(t, failure)
	assert.Equal(t, "SMTP server is not configured", failure.Key)
}

func TestReminderLease(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30)
	reminder, err := model.CreateReceivableBillReminder(validReminderInput(site.Id), now)
	require.NoError(t, err)

	lease, ok, err := model.ClaimReminder(reminder.Id, now.Unix())
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, now.Unix()+1800, lease, "a claim lasts 30 minutes")
	assert.Equal(t, lease, storedReminder(t, db, reminder.Id).LeaseUntil)

	_, ok, err = model.ClaimReminder(reminder.Id, now.Unix())
	require.NoError(t, err)
	assert.False(t, ok, "a claimed reminder cannot be claimed again")

	later := now.Add(31 * time.Minute)
	expiredLease, ok, err := model.ClaimReminder(reminder.Id, later.Unix())
	require.NoError(t, err)
	require.True(t, ok, "an expired lease can be claimed again")
	assert.Equal(t, later.Unix()+1800, expiredLease)

	renewed, err := model.RenewReminderLease(reminder.Id, expiredLease)
	require.NoError(t, err)
	require.Positive(t, renewed, "the lease is still held, so it is pushed out")
	assert.Equal(t, renewed, storedReminder(t, db, reminder.Id).LeaseUntil)
	lost, err := model.RenewReminderLease(reminder.Id, expiredLease)
	require.NoError(t, err)
	assert.Zero(t, lost, "renewing a lease that moved on reports it is gone")

	written, err := model.FinishReminder(reminder.Id, expiredLease, map[string]any{"last_notify_kind": model.ReminderNotifyAmount})
	require.NoError(t, err)
	assert.False(t, written, "the lease was renewed, the old one writes nothing")
	assert.Empty(t, storedReminder(t, db, reminder.Id).LastNotifyKind)

	written, err = model.FinishReminder(reminder.Id, renewed, map[string]any{"last_notify_kind": model.ReminderNotifyAmount})
	require.NoError(t, err)
	assert.True(t, written)
	stored := storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyAmount, stored.LastNotifyKind)
	assert.Zero(t, stored.LeaseUntil, "finishing releases the lease")
	require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.ReceivableBillReminder{}).Error)

	// A panic while sending must stop the renewing too. Were the lease renewed for ever, the
	// reminder could never be claimed again and both its notices would go silent, with only a
	// panic line in the log to say so.
	previousInterval := service.ReminderLeaseRenewInterval
	t.Cleanup(func() { service.ReminderLeaseRenewInterval = previousInterval })
	service.ReminderLeaseRenewInterval = 20 * time.Millisecond
	previousMonday := reminderTime(11, 23, 0, 0)
	addReminderWeekBills(t, db, site.Id)
	// The scan reads the daily bills twice for a cycle notice: once to pick the reminders worth
	// claiming, and once more after the claim, when the reminder is judged again and the notice
	// is written from that read. The second read is inside the send.
	var billReads atomic.Int64
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("reminder_test:panic", func(tx *gorm.DB) {
		if tx.Statement.Table == "receivable_bills" && billReads.Add(1) == 2 {
			panic("the daily bills blew up")
		}
	}))
	t.Cleanup(func() { assert.NoError(t, db.Callback().Query().Remove("reminder_test:panic")) })

	logged := captureReminderLogs(t)
	cycling := createScanReminder(t, db, cycleReminderInput(site.Id, []int{1}), previousMonday,
		map[string]any{"cycle_end": previousMonday.Unix()})
	sentAt := reminderTime(11, 30, 9, 30)
	service.RunReceivableBillReminderScan(context.Background(), sentAt)
	claimed := sentAt.Unix() + 1800
	stored = storedReminder(t, db, cycling.Id)
	assert.Equal(t, claimed, stored.LeaseUntil, "the claim stands; the panic wrote nothing")
	assert.Equal(t, previousMonday.Unix(), stored.CycleEnd, "the cursor did not move, so the next scan judges it again")
	assert.Empty(t, stored.LastNotifyKind)
	assert.Empty(t, sentEmails())
	assert.Contains(t, logged(), common.LogText("bill reminder #%d send panicked: %v", cycling.Id, "the daily bills blew up"))
	assert.Never(t, func() bool {
		var current model.ReceivableBillReminder
		return db.First(&current, cycling.Id).Error == nil && current.LeaseUntil != claimed
	}, 300*time.Millisecond, 20*time.Millisecond, "the lease must stop being renewed once the send has ended")
	// The lease now runs out on its own, so the reminder comes back on a later scan.
	_, ok, err = model.ClaimReminder(cycling.Id, claimed+1)
	require.NoError(t, err)
	assert.True(t, ok)
}

type reminderSentEmail struct{ Subject, Receiver, Content string }

// setupReminderScanTest prepares a reminder scan: the site and reminder fixtures, an empty
// WeCom robot table, and an email channel that records what it was asked to send instead of
// sending it.
func setupReminderScanTest(t *testing.T) (*gorm.DB, *model.ThirdPartySite, func() []reminderSentEmail) {
	t.Helper()
	db, site := setupReceivableBillReminderTest(t)
	previous := service.ReminderEmailOptions
	t.Cleanup(func() { service.ReminderEmailOptions = previous })
	var mutex sync.Mutex
	var sent []reminderSentEmail
	service.ReminderEmailOptions.Send = func(subject, receiver, content string) error {
		mutex.Lock()
		defer mutex.Unlock()
		sent = append(sent, reminderSentEmail{subject, receiver, content})
		return nil
	}
	return db, site, func() []reminderSentEmail {
		mutex.Lock()
		defer mutex.Unlock()
		return slices.Clone(sent)
	}
}

// captureReminderLogs sends the server log into a buffer for the rest of the test and
// returns a reader of what has been logged so far.
func captureReminderLogs(t *testing.T) func() string {
	t.Helper()
	var logs bytes.Buffer
	common.LogWriterMu.Lock()
	previous := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logs
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previous
		common.LogWriterMu.Unlock()
	})
	return func() string {
		common.LogWriterMu.Lock()
		defer common.LogWriterMu.Unlock()
		return logs.String()
	}
}

func storedReminder(t *testing.T, db *gorm.DB, id int) model.ReceivableBillReminder {
	t.Helper()
	var reminder model.ReceivableBillReminder
	require.NoError(t, db.First(&reminder, id).Error)
	return reminder
}

// createScanReminder stores a reminder and then puts its columns where the test needs them,
// cursors included, which a create never would.
func createScanReminder(t *testing.T, db *gorm.DB, input model.ReceivableBillReminderInput, now time.Time, columns map[string]any) *model.ReceivableBillReminder {
	t.Helper()
	reminder, err := model.CreateReceivableBillReminder(input, now)
	require.NoError(t, err)
	if len(columns) > 0 {
		require.NoError(t, db.Model(reminder).Updates(columns).Error)
		require.NoError(t, db.First(reminder, reminder.Id).Error)
	}
	return reminder
}

// clearScanReminders empties the reminder table between the parts of a scan test.
func clearScanReminders(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.ReceivableBillReminder{}).Error)
}

// cycleReminderInput is a weekly cycle reminder on the given weekdays, email only.
func cycleReminderInput(siteID int, days []int) model.ReceivableBillReminderInput {
	return model.ReceivableBillReminderInput{
		Name: "Cycle", SiteId: siteID, CycleEnabled: true, CycleType: model.ReminderCycleWeek, CycleDays: days,
		EmailRecipients: []string{"ops@example.com"},
	}
}

// addReminderHours writes count successful hours of 500000 quota ($1) each from the hour at
// first on, so a reminder's amount total has something to add up.
func addReminderHours(t *testing.T, db *gorm.DB, siteID int, first time.Time, count int) {
	t.Helper()
	for i := range int64(count) {
		hour := &model.ReceivableBillHour{SiteId: siteID, BillHour: first.Unix() + i*3600, Quota: 500000,
			QuotaPerUnit: model.ReceivableBillQuotaPerUnit, Status: model.ReceivableBillStatusSuccess}
		require.NoError(t, db.Create(hour).Error)
	}
}

// addReminderBills writes one daily bill of 500000 quota ($1) per date, with the status the
// map gives.
func addReminderBills(t *testing.T, db *gorm.DB, siteID int, statuses map[int]string) {
	t.Helper()
	require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.ReceivableBill{}).Error)
	for date, status := range statuses {
		bill := &model.ReceivableBill{SiteId: siteID, BillDate: date, Quota: 500000,
			QuotaPerUnit: model.ReceivableBillQuotaPerUnit, Status: status}
		require.NoError(t, db.Create(bill).Error)
	}
}

func TestReminderScanAmountTrigger(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30) // the latest hour due is 09:00, so the bound is 10:00
	addReminderHours(t, db, site.Id, reminderTime(12, 1, 0, 0), 10)
	fromHour := reminderTime(12, 1, 0, 0).Unix()
	scan := func() { service.RunReceivableBillReminderScan(context.Background(), now) }

	// $10 accrued over ten hours is below an $11 threshold
	below := validReminderInput(site.Id)
	below.AmountThreshold = "11"
	reminder := createScanReminder(t, db, below, now, map[string]any{"amount_from_hour": fromHour})
	scan()
	stored := storedReminder(t, db, reminder.Id)
	assert.Empty(t, stored.LastNotifyKind, "below the threshold nothing is sent")
	assert.Equal(t, fromHour, stored.AmountFromHour, "the cursor stays where it was")
	assert.Empty(t, sentEmails())
	clearScanReminders(t, db)

	input := validReminderInput(site.Id)
	input.AmountThreshold = "10"
	reminder = createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": fromHour})
	scan()
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyAmount, stored.LastNotifyKind)
	assert.Equal(t, model.ReminderStatusSuccess, stored.LastNotifyStatus)
	assert.Equal(t, now.Unix(), stored.LastNotifiedAt)
	assert.Equal(t, reminderTime(12, 1, 10, 0).Unix(), stored.AmountFromHour, "the cursor moves to the first hour not counted")
	assert.Zero(t, stored.LeaseUntil, "the lease is released")
	sent := sentEmails()
	require.Len(t, sent, 1)
	assert.Equal(t, "【账单提醒】site-a 累计消费已达 $10.00", sent[0].Subject)
	assert.Equal(t, "ops@example.com", sent[0].Receiver)
	assert.Contains(t, sent[0].Content, "2026-12-01 00:00 ~ 2026-12-01 10:00")
	assert.Contains(t, sent[0].Content, "$10.000000")

	// the same reminder does not send again: the cursor has moved past the hours
	scan()
	assert.Len(t, sentEmails(), 1)
	clearScanReminders(t, db)

	disabled := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": fromHour, "enabled": false})
	scan()
	assert.Empty(t, storedReminder(t, db, disabled.Id).LastNotifyKind, "a disabled reminder is not processed")
	assert.Len(t, sentEmails(), 1)
	clearScanReminders(t, db)

	// A reminder stored with no amount start is wrong: the total would begin in 1970, stop at
	// the first missing hour and never reach the threshold, with nothing said about why.
	logged := captureReminderLogs(t)
	broken := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": 0})
	scan()
	assert.Empty(t, storedReminder(t, db, broken.Id).LastNotifyKind)
	assert.Zero(t, storedReminder(t, db, broken.Id).AmountFromHour, "the cursor is left for a save to reset")
	assert.Len(t, sentEmails(), 1)
	skipNotice := common.LogText("bill reminder #%d has no amount start hour, its amount notice is skipped", broken.Id)
	assert.Contains(t, logged(), skipNotice)
	scan()
	assert.Equal(t, 1, strings.Count(logged(), skipNotice), "one broken row must not fill the log")
	clearScanReminders(t, db)

	onDeletedSite := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": fromHour})
	require.NoError(t, db.Delete(site).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Model(site).Update("deleted_at", nil).Error) })
	scan()
	assert.Empty(t, storedReminder(t, db, onDeletedSite.Id).LastNotifyKind, "a reminder of a deleted site is not processed")
	assert.Len(t, sentEmails(), 1)
}

func TestReminderScanCycleTrigger(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	// 2026-11-30 and 2026-11-23 are Mondays, 2026-12-02 is a Wednesday.
	monday, previousMonday := reminderTime(11, 30, 0, 0), reminderTime(11, 23, 0, 0)
	billStatuses := func(first, last int, status map[int]string) map[int]string {
		statuses := map[int]string{}
		for date := first; date <= last; date++ {
			statuses[date] = model.ReceivableBillStatusSuccess
		}
		for date, s := range status {
			statuses[date] = s
		}
		return statuses
	}
	weekly := func(cycleEnd int64) *model.ReceivableBillReminder {
		return createScanReminder(t, db, cycleReminderInput(site.Id, []int{1}), previousMonday, map[string]any{"cycle_end": cycleEnd})
	}
	scan := func(now time.Time) { service.RunReceivableBillReminderScan(context.Background(), now) }

	addReminderBills(t, db, site.Id, billStatuses(20261123, 20261129, nil))
	reminder := weekly(previousMonday.Unix())
	for _, at := range []time.Time{reminderTime(11, 30, 8, 30), reminderTime(11, 30, 8, 59)} {
		scan(at)
		stored := storedReminder(t, db, reminder.Id)
		assert.Empty(t, stored.LastNotifyKind, "today's boundary waits for 9:00, %s is too early", at)
		assert.Equal(t, previousMonday.Unix(), stored.CycleEnd)
		assert.Empty(t, sentEmails())
	}

	scan(reminderTime(11, 30, 9, 0)) // 9:00 sharp is late enough
	stored := storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyCycle, stored.LastNotifyKind)
	assert.Equal(t, model.ReminderStatusSuccess, stored.LastNotifyStatus)
	assert.Equal(t, monday.Unix(), stored.CycleEnd, "the cursor moves to the boundary just handled")
	assert.False(t, stored.AmountSentInCycle)
	sent := sentEmails()
	require.Len(t, sent, 1)
	assert.Equal(t, "【账单提醒】site-a 2026-11-23 ~ 2026-11-29 账单", sent[0].Subject)
	assert.Contains(t, sent[0].Content, "$7.000000")
	assert.NotContains(t, sent[0].Content, "未同步成功")
	clearScanReminders(t, db)

	// a day still retrying holds the notice back until 12:00, then it goes out saying so
	addReminderBills(t, db, site.Id, billStatuses(20261123, 20261129, map[int]string{20261125: model.ReceivableBillStatusRetrying}))
	reminder = weekly(previousMonday.Unix())
	for _, at := range []time.Time{reminderTime(11, 30, 9, 30), reminderTime(11, 30, 11, 59)} {
		scan(at)
		assert.Empty(t, storedReminder(t, db, reminder.Id).LastNotifyKind, "an unfinished day is waited for until 12:00, %s is too early", at)
		assert.Len(t, sentEmails(), 1)
	}

	scan(reminderTime(11, 30, 12, 0)) // 12:00 sharp sends whatever the daily bills say
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyCycle, stored.LastNotifyKind)
	assert.Equal(t, monday.Unix(), stored.CycleEnd)
	sent = sentEmails()
	require.Len(t, sent, 2)
	assert.Contains(t, sent[1].Content, "2026-11-25")
	assert.Contains(t, sent[1].Content, "未同步成功")
	assert.Contains(t, sent[1].Content, "$6.000000", "an unfinished day is not in the total")
	clearScanReminders(t, db)

	// a boundary earlier than today is handled at once, 9:00 and the daily bills aside
	addReminderBills(t, db, site.Id, billStatuses(20261123, 20261129, map[int]string{20261127: model.ReceivableBillStatusRetrying}))
	reminder = weekly(previousMonday.Unix())
	scan(reminderTime(12, 2, 3, 0))
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyCycle, stored.LastNotifyKind)
	assert.Equal(t, monday.Unix(), stored.CycleEnd, "the boundary before today, not today")
	sent = sentEmails()
	require.Len(t, sent, 3)
	assert.Equal(t, "【账单提醒】site-a 2026-11-23 ~ 2026-11-29 账单", sent[2].Subject)
	clearScanReminders(t, db)

	// two boundaries missed while the service was down come out as one period
	addReminderBills(t, db, site.Id, billStatuses(20261116, 20261129, nil))
	reminder = weekly(reminderTime(11, 16, 0, 0).Unix())
	scan(reminderTime(12, 2, 3, 0))
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, monday.Unix(), stored.CycleEnd)
	sent = sentEmails()
	require.Len(t, sent, 4)
	assert.Equal(t, "【账单提醒】site-a 2026-11-16 ~ 2026-11-29 账单", sent[3].Subject)
	assert.Contains(t, sent[3].Content, "$14.000000")
	clearScanReminders(t, db)

	// a reminder stored with no boundary is wrong: it is skipped and logged, never sent
	logged := captureReminderLogs(t)
	reminder = weekly(0)
	scan(reminderTime(12, 2, 3, 0))
	stored = storedReminder(t, db, reminder.Id)
	assert.Empty(t, stored.LastNotifyKind)
	assert.Zero(t, stored.CycleEnd)
	assert.Len(t, sentEmails(), 4, "no notice goes out for a reminder with no boundary")
	skipNotice := common.LogText("bill reminder #%d has no handled cycle boundary, its cycle notice is skipped", reminder.Id)
	assert.Contains(t, logged(), skipNotice)
	scan(reminderTime(12, 2, 3, 1))
	assert.Equal(t, 1, strings.Count(logged(), skipNotice), "one broken row must not fill the log")
}

// TestReminderScheduleChangeNeitherRepeatsNorSkips edits the days of a cycle reminder that stays
// on, to an earlier weekday and to a later one, and checks the notice that follows: it starts
// where the last notice ended, so no day is in two notices and none is in neither.
func TestReminderScheduleChangeNeitherRepeatsNorSkips(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	// 2026-11-27 is a Friday, 11-28 a Saturday, 11-30 a Monday and 12-03 a Thursday.
	statuses := map[int]string{}
	for day := reminderTime(11, 20, 0, 0); day.Before(reminderTime(12, 3, 0, 0)); day = day.AddDate(0, 0, 1) {
		statuses[model.ReceivableBillDate(day)] = model.ReceivableBillStatusSuccess
	}
	addReminderBills(t, db, site.Id, statuses)
	scan := func(now time.Time) { service.RunReceivableBillReminderScan(context.Background(), now) }
	reschedule := func(id int, days []int, at time.Time) *model.ReceivableBillReminder {
		t.Helper()
		got, err := model.UpdateReceivableBillReminder(id, cycleReminderInput(site.Id, days), at)
		require.NoError(t, err)
		return got
	}

	// Every Friday: the notice of 20 to 26 November goes out on Friday the 27th.
	reminder := createScanReminder(t, db, cycleReminderInput(site.Id, []int{5}), reminderTime(11, 20, 10, 0), nil)
	scan(reminderTime(11, 27, 9, 30))
	require.Len(t, sentEmails(), 1)
	require.Equal(t, "【账单提醒】site-a 2026-11-20 ~ 2026-11-26 账单", sentEmails()[0].Subject)
	require.Equal(t, reminderTime(11, 27, 0, 0).Unix(), storedReminder(t, db, reminder.Id).CycleEnd)

	// Moved to Monday on Saturday the 28th. Starting over from the latest Monday, the 23rd,
	// would send the 23rd to the 26th again; the next notice starts on the 27th instead.
	got := reschedule(reminder.Id, []int{1}, reminderTime(11, 28, 10, 0))
	assert.Equal(t, reminderTime(11, 27, 0, 0).Unix(), got.CycleEnd)
	scan(reminderTime(11, 30, 9, 30))
	sent := sentEmails()
	require.Len(t, sent, 2)
	assert.Equal(t, "【账单提醒】site-a 2026-11-27 ~ 2026-11-29 账单", sent[1].Subject)
	assert.Contains(t, sent[1].Content, "$3.000000")
	for _, date := range []string{"2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26"} {
		assert.NotContains(t, sent[1].Content, date, "the notice of the 27th had it already")
	}
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), storedReminder(t, db, reminder.Id).CycleEnd)
	clearScanReminders(t, db)

	// Every Monday, handled up to Monday 30 November; Thursday is added on Thursday 3 December
	// at 10:00. Starting over from that Thursday would skip the 30th to the 2nd; the reminder
	// day has passed, so the notice of those days goes out at once instead.
	reminder = createScanReminder(t, db, cycleReminderInput(site.Id, []int{1}), reminderTime(11, 30, 10, 0), nil)
	require.Equal(t, reminderTime(11, 30, 0, 0).Unix(), reminder.CycleEnd)
	got = reschedule(reminder.Id, []int{1, 4}, reminderTime(12, 3, 10, 0))
	assert.Equal(t, reminderTime(11, 30, 0, 0).Unix(), got.CycleEnd)
	scan(reminderTime(12, 3, 10, 0))
	sent = sentEmails()
	require.Len(t, sent, 3)
	assert.Equal(t, "【账单提醒】site-a 2026-11-30 ~ 2026-12-02 账单", sent[2].Subject)
	assert.Contains(t, sent[2].Content, "$3.000000")
	assert.Equal(t, reminderTime(12, 3, 0, 0).Unix(), storedReminder(t, db, reminder.Id).CycleEnd)
}

// TestReminderCycleNoticeTotalAndMissingAgree has a daily bill finish syncing between the scan's
// first read and the notice. Whatever the notice says comes from one read: the day is either in
// the total or named as not synced, never both and never neither.
func TestReminderCycleNoticeTotalAndMissingAgree(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	statuses := map[int]string{}
	for date := 20261123; date <= 20261129; date++ {
		statuses[date] = model.ReceivableBillStatusSuccess
	}
	statuses[20261125] = model.ReceivableBillStatusRetrying
	addReminderBills(t, db, site.Id, statuses)
	reminder := createScanReminder(t, db, cycleReminderInput(site.Id, []int{1}), reminderTime(11, 23, 10, 0), nil)
	require.Equal(t, reminderTime(11, 23, 0, 0).Unix(), reminder.CycleEnd)

	var reads atomic.Int64
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("reminder_test:bill_synced", func(tx *gorm.DB) {
		if tx.Statement.Table != "receivable_bills" || reads.Add(1) != 1 {
			return
		}
		assert.NoError(t, db.Model(&model.ReceivableBill{}).Where("site_id = ? AND bill_date = ?", site.Id, 20261125).
			Update("status", model.ReceivableBillStatusSuccess).Error)
	}))
	t.Cleanup(func() { assert.NoError(t, db.Callback().Query().Remove("reminder_test:bill_synced")) })

	// At 12:00 the notice goes out whatever the daily bills say, so the day still retrying at the
	// first read does not hold it back.
	service.RunReceivableBillReminderScan(context.Background(), reminderTime(11, 30, 12, 0))
	require.GreaterOrEqual(t, reads.Load(), int64(2), "the bill changed between two reads")
	sent := sentEmails()
	require.Len(t, sent, 1)
	assert.Equal(t, "【账单提醒】site-a 2026-11-23 ~ 2026-11-29 账单", sent[0].Subject)
	assert.Contains(t, sent[0].Content, "$7.000000")
	assert.NotContains(t, sent[0].Content, "未同步成功", "the day in the total is not named as missing too")
}

// TestReminderScanJudgesAgainOnceClaimed changes a due reminder after the scan has read it and
// before the scan claims it, as when the reminder waits behind slower sends for a free slot. It
// is judged again on the row as it is when claimed: no longer due, it is let go unsent.
func TestReminderScanJudgesAgainOnceClaimed(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30) // the latest hour due is 09:00
	fromHour := reminderTime(12, 1, 0, 0).Unix()
	addReminderHours(t, db, site.Id, reminderTime(12, 1, 0, 0), 10) // $10 by 10:00
	input := validReminderInput(site.Id)
	input.AmountThreshold = "10"

	// The first write a scan makes is the claim: a change made right before it, ahead of the
	// claim's own transaction, lands between the scan's read and the claim.
	var armed atomic.Bool
	var target int
	var change map[string]any
	require.NoError(t, db.Callback().Update().Before("gorm:begin_transaction").Register("reminder_test:change_before_claim", func(tx *gorm.DB) {
		if tx.Statement.Table != "receivable_bill_reminders" || !armed.CompareAndSwap(true, false) {
			return
		}
		assert.NoError(t, db.Model(&model.ReceivableBillReminder{}).Where("id = ?", target).Updates(change).Error)
	}))
	t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove("reminder_test:change_before_claim")) })

	for name, columns := range map[string]map[string]any{
		"disabled":         {"enabled": false},
		"threshold raised": {"amount_threshold_quota": int64(5500000)}, // $11
	} {
		reminder := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": fromHour})
		target, change = reminder.Id, columns
		armed.Store(true)
		service.RunReceivableBillReminderScan(context.Background(), now)
		require.False(t, armed.Load(), "%s: the change was made before the claim", name)
		stored := storedReminder(t, db, reminder.Id)
		assert.Empty(t, sentEmails(), name)
		assert.Empty(t, stored.LastNotifyKind, name)
		assert.Equal(t, fromHour, stored.AmountFromHour, "%s: the cursor stays", name)
		assert.Zero(t, stored.LeaseUntil, "%s: the claim is given back", name)
		clearScanReminders(t, db)
	}

	// Unchanged, the same reminder is sent: the second judgement agrees with the first.
	reminder := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": fromHour})
	service.RunReceivableBillReminderScan(context.Background(), now)
	assert.Equal(t, model.ReminderNotifyAmount, storedReminder(t, db, reminder.Id).LastNotifyKind)
	assert.Len(t, sentEmails(), 1)
}

// TestReminderListKeepsGoing covers the list endpoint on rows it cannot fully show: a JSON
// column that cannot be parsed is logged and shown empty instead of failing the whole list, and
// no amount total is worked out for a reminder that is disabled or has no amount start hour.
func TestReminderListKeepsGoing(t *testing.T) {
	db, site, _ := setupReminderScanTest(t)
	now := time.Now().In(model.ReceivableBillLocation)
	logged := captureReminderLogs(t)
	input := validReminderInput(site.Id)
	running := createScanReminder(t, db, input, now, nil)
	broken := createScanReminder(t, db, input, now, map[string]any{
		"email_recipients": "not json", "wecom_robot_ids": "[1,", "cycle_days": "{}", "last_notify_detail": "[{",
	})
	disabled := createScanReminder(t, db, input, now, map[string]any{"enabled": false})
	noStart := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": 0})

	list, body := reminderCall[[]reminderView](t, http.MethodGet, "/api/receivable_bill/reminders", "", 0, GetReceivableBillReminders)
	require.True(t, list.Success, body)
	views := map[int]reminderView{}
	for _, view := range list.Data {
		views[view.Id] = view
	}
	require.Len(t, views, 4)
	assert.NotNil(t, views[running.Id].AmountProgress)
	assert.Equal(t, []string{"ops@example.com"}, views[running.Id].EmailRecipients)

	shown := views[broken.Id]
	assert.Equal(t, []string{}, shown.EmailRecipients)
	assert.Equal(t, []int{}, shown.WecomRobotIds)
	assert.Equal(t, []int{}, shown.CycleDays)
	assert.Nil(t, shown.LastNotifyDetail)
	assert.Equal(t, "Reminder", shown.Name, "the rest of the row is shown as stored")
	assert.NotContains(t, body, `"email_recipients":null`, "an unreadable list is empty, not null")
	brokenRow := storedReminder(t, db, broken.Id)
	_, parseErr := brokenRow.EmailList()
	require.Error(t, parseErr)
	assert.Contains(t, logged(), common.LogText("bill reminder #%d has an unreadable %s column, it is shown empty: %v",
		broken.Id, "email_recipients", parseErr))

	assert.Nil(t, views[disabled.Id].AmountProgress, "a disabled reminder has no total running")
	assert.Nil(t, views[noStart.Id].AmountProgress, "a total from 1970 is not worked out")
}

// bothReminderInput turns on both reminders with a $7 threshold, a weekly Monday cycle and
// the combine mode given.
func bothReminderInput(siteID int, mode string) model.ReceivableBillReminderInput {
	return model.ReceivableBillReminderInput{
		Name: "Both", SiteId: siteID, AmountEnabled: true, AmountThreshold: "7",
		CycleEnabled: true, CycleType: model.ReminderCycleWeek, CycleDays: []int{1},
		CombineMode: mode, EmailRecipients: []string{"ops@example.com"},
	}
}

// addReminderWeekBills writes the successful daily bills of 2026-11-23 to 2026-11-29.
func addReminderWeekBills(t *testing.T, db *gorm.DB, siteID int) {
	t.Helper()
	statuses := map[int]string{}
	for date := 20261123; date <= 20261129; date++ {
		statuses[date] = model.ReceivableBillStatusSuccess
	}
	addReminderBills(t, db, siteID, statuses)
}

func TestReminderExclusiveMode(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	monday, previousMonday := reminderTime(11, 30, 0, 0), reminderTime(11, 23, 0, 0)
	addReminderWeekBills(t, db, site.Id)
	addReminderHours(t, db, site.Id, monday, 7) // 2026-11-30 00:00 to 06:00, $7 in all
	input := bothReminderInput(site.Id, model.ReminderModeExclusive)
	scan := func(now time.Time) { service.RunReceivableBillReminderScan(context.Background(), now) }

	// an amount reminder already sent in this cycle skips the cycle notice
	skipped := createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": previousMonday.Unix(), "amount_from_hour": reminderTime(11, 29, 10, 0).Unix(), "amount_sent_in_cycle": true,
	})
	scan(reminderTime(11, 30, 9, 30))
	stored := storedReminder(t, db, skipped.Id)
	assert.Equal(t, model.ReminderNotifyCycleSkipped, stored.LastNotifyKind)
	assert.Equal(t, model.ReminderStatusSkipped, stored.LastNotifyStatus)
	assert.Equal(t, monday.Unix(), stored.CycleEnd, "the cursor moves on even though nothing was sent")
	assert.False(t, stored.AmountSentInCycle, "the flag is cleared for the new cycle")
	assert.Equal(t, monday.Unix(), stored.AmountFromHour, "exclusive mode moves the amount start to the boundary")
	assert.Empty(t, stored.LastNotifyDetail)
	assert.Empty(t, sentEmails(), "a skipped cycle notice sends nothing")
	clearScanReminders(t, db)

	// the cycle notice goes out and moves the amount start too
	reminder := createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": previousMonday.Unix(), "amount_from_hour": reminderTime(11, 29, 10, 0).Unix(),
	})
	scan(reminderTime(11, 30, 9, 30))
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyCycle, stored.LastNotifyKind)
	assert.Equal(t, monday.Unix(), stored.CycleEnd)
	assert.Equal(t, monday.Unix(), stored.AmountFromHour, "exclusive mode moves the amount start to the boundary")
	assert.Len(t, sentEmails(), 1)
	clearScanReminders(t, db)

	// a cycle still to be handled pauses the amount reminder, threshold reached or not
	paused := createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": previousMonday.Unix(), "amount_from_hour": monday.Unix(),
	})
	scan(reminderTime(11, 30, 8, 0)) // before 9:00, so the cycle notice is still waiting
	stored = storedReminder(t, db, paused.Id)
	assert.Empty(t, stored.LastNotifyKind, "the amount reminder waits for the cycle to be handled")
	assert.Equal(t, monday.Unix(), stored.AmountFromHour)
	assert.Equal(t, previousMonday.Unix(), stored.CycleEnd)
	assert.Len(t, sentEmails(), 1)
	clearScanReminders(t, db)

	// A reminder stored with no boundary has no cycle to wait for, so it must not pause the
	// amount reminder too: that would turn one broken cursor into no notices at all, and only
	// a log line would say why.
	logged := captureReminderLogs(t)
	broken := createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": 0, "amount_from_hour": monday.Unix(),
	})
	scan(reminderTime(11, 30, 8, 0))
	stored = storedReminder(t, db, broken.Id)
	assert.Equal(t, model.ReminderNotifyAmount, stored.LastNotifyKind, "the amount reminder runs on its own")
	assert.Equal(t, reminderTime(11, 30, 7, 0).Unix(), stored.AmountFromHour)
	assert.True(t, stored.AmountSentInCycle, "exclusive mode records that an amount notice went out")
	assert.Zero(t, stored.CycleEnd, "the cycle is left alone until the reminder is saved again")
	sent := sentEmails()
	require.Len(t, sent, 2)
	assert.Equal(t, "【账单提醒】site-a 累计消费已达 $7.00", sent[1].Subject)
	assert.Contains(t, logged(), common.LogText("bill reminder #%d has no handled cycle boundary, its cycle notice is skipped", broken.Id))
}

func TestReminderConcurrentMode(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	monday, previousMonday := reminderTime(11, 30, 0, 0), reminderTime(11, 23, 0, 0)
	addReminderWeekBills(t, db, site.Id)
	addReminderHours(t, db, site.Id, monday, 7) // 2026-11-30 00:00 to 06:00, $7 in all
	input := bothReminderInput(site.Id, model.ReminderModeConcurrent)
	scan := func(now time.Time) { service.RunReceivableBillReminderScan(context.Background(), now) }

	// the cycle notice must not clear the amount total, or a weekly reminder with a
	// threshold above one week of spending would never reach it
	reminder := createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": previousMonday.Unix(), "amount_from_hour": reminderTime(11, 29, 10, 0).Unix(),
	})
	scan(reminderTime(11, 30, 9, 30))
	stored := storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyCycle, stored.LastNotifyKind)
	assert.Equal(t, monday.Unix(), stored.CycleEnd)
	assert.Equal(t, reminderTime(11, 29, 10, 0).Unix(), stored.AmountFromHour, "concurrent mode leaves the amount start alone")
	assert.Len(t, sentEmails(), 1)
	clearScanReminders(t, db)

	// a cycle still to be handled does not pause the amount reminder
	reminder = createScanReminder(t, db, input, previousMonday, map[string]any{
		"cycle_end": previousMonday.Unix(), "amount_from_hour": monday.Unix(),
	})
	scan(reminderTime(11, 30, 8, 0))
	stored = storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderNotifyAmount, stored.LastNotifyKind)
	assert.Equal(t, reminderTime(11, 30, 7, 0).Unix(), stored.AmountFromHour)
	assert.Equal(t, previousMonday.Unix(), stored.CycleEnd, "the cycle is still to be handled")
	assert.False(t, stored.AmountSentInCycle, "the flag only matters in exclusive mode")
	sent := sentEmails()
	require.Len(t, sent, 2)
	assert.Equal(t, "【账单提醒】site-a 累计消费已达 $7.00", sent[1].Subject)
}

func TestReminderChannelResults(t *testing.T) {
	db, site, _ := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30)
	fromHour := reminderTime(12, 1, 0, 0).Unix()
	addReminderHours(t, db, site.Id, reminderTime(12, 1, 0, 0), 10)
	var wecomFails atomic.Bool
	_, calls := wecomFakeServer(t, func(int, map[string]any) (int, string) {
		if wecomFails.Load() {
			return http.StatusOK, `{"errcode":93000}`
		}
		return http.StatusOK, `{"errcode":0,"errmsg":"ok"}`
	})
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)
	offRobot := createWecomRobot(t, "Off", "wecom-off-key-0001", "zh-CN", false)

	var emailFails atomic.Bool
	var emailCount atomic.Int64
	service.ReminderEmailOptions.Send = func(string, string, string) error {
		emailCount.Add(1)
		if emailFails.Load() {
			return common.NewMessage("SMTP server is not configured")
		}
		return nil
	}
	amountInput := func(robots []int) model.ReceivableBillReminderInput {
		input := validReminderInput(site.Id)
		input.AmountThreshold = "10"
		input.WecomRobotIds = robots
		return input
	}
	channelResults := func(id int) []service.ReminderChannelResult {
		t.Helper()
		var parsed []service.ReminderChannelResult
		require.NoError(t, common.UnmarshalJsonStr(storedReminder(t, db, id).LastNotifyDetail, &parsed))
		return parsed
	}
	scan := func() { service.RunReceivableBillReminderScan(context.Background(), now) }

	// one robot takes the message, the other is disabled: part of the channels failed
	reminder := createScanReminder(t, db, amountInput([]int{robot.Id, offRobot.Id}), now, map[string]any{"amount_from_hour": fromHour})
	scan()
	assert.Equal(t, model.ReminderStatusPartial, storedReminder(t, db, reminder.Id).LastNotifyStatus)
	parsed := channelResults(reminder.Id)
	require.Len(t, parsed, 3)
	assert.Equal(t, service.ReminderChannelResult{Channel: service.ReminderChannelEmail, Recipients: 1,
		Status: model.ReminderStatusSuccess}, parsed[0])
	assert.Equal(t, service.ReminderChannelResult{Channel: service.ReminderChannelWecom, RobotId: robot.Id,
		Status: model.ReminderStatusSuccess}, parsed[1])
	assert.Equal(t, offRobot.Id, parsed[2].RobotId)
	assert.Equal(t, model.ReminderStatusFailed, parsed[2].Status)
	require.NotNil(t, parsed[2].Error)
	assert.Equal(t, "The robot is disabled", parsed[2].Error.Key)
	clearScanReminders(t, db)

	reminder = createScanReminder(t, db, amountInput([]int{robot.Id}), now, map[string]any{"amount_from_hour": fromHour})
	scan()
	assert.Equal(t, model.ReminderStatusSuccess, storedReminder(t, db, reminder.Id).LastNotifyStatus)
	assert.Len(t, channelResults(reminder.Id), 2)
	clearScanReminders(t, db)

	// every channel fails: the notice counts as handled all the same and is not sent again
	wecomFails.Store(true)
	emailFails.Store(true)
	reminder = createScanReminder(t, db, amountInput([]int{robot.Id}), now, map[string]any{"amount_from_hour": fromHour})
	scan()
	stored := storedReminder(t, db, reminder.Id)
	assert.Equal(t, model.ReminderStatusFailed, stored.LastNotifyStatus)
	assert.Equal(t, reminderTime(12, 1, 10, 0).Unix(), stored.AmountFromHour, "a failed send moves the cursor all the same")
	parsed = channelResults(reminder.Id)
	require.Len(t, parsed, 2)
	require.NotNil(t, parsed[0].Error)
	assert.Equal(t, "SMTP server is not configured", parsed[0].Error.Key)
	require.NotNil(t, parsed[1].Error)
	assert.Equal(t, "The robot address is invalid, or the robot has been removed from the group chat", parsed[1].Error.Key)
	emailsSoFar, callsSoFar := emailCount.Load(), len(calls())
	scan()
	assert.Equal(t, emailsSoFar, emailCount.Load(), "a failed reminder is not retried")
	assert.Len(t, calls(), callsSoFar)
	clearScanReminders(t, db)

	// nothing left to send through, every robot deleted and every address removed
	empty := createScanReminder(t, db, amountInput(nil), now, map[string]any{
		"amount_from_hour": fromHour, "email_recipients": "[]", "wecom_robot_ids": "[]",
	})
	scan()
	stored = storedReminder(t, db, empty.Id)
	assert.Equal(t, model.ReminderNotifyAmount, stored.LastNotifyKind)
	assert.Equal(t, model.ReminderStatusFailed, stored.LastNotifyStatus)
	parsed = channelResults(empty.Id)
	require.Len(t, parsed, 1)
	require.NotNil(t, parsed[0].Error)
	assert.Equal(t, "No notification channel is available", parsed[0].Error.Key)
}

func TestReminderTestEndpointAndProgress(t *testing.T) {
	db, site, sentEmails := setupReminderScanTest(t)
	now := reminderTime(12, 1, 10, 30)
	addReminderHours(t, db, site.Id, reminderTime(12, 1, 0, 0), 4) // $4 so far, hours 00:00 to 03:00
	_, calls := wecomFakeServer(t, wecomAnswer)
	robot := createWecomRobot(t, "Ops", wecomRobotTestKey, "zh-CN", true)

	input := validReminderInput(site.Id)
	input.AmountThreshold = "10"
	input.WecomRobotIds = []int{robot.Id}
	reminder := createScanReminder(t, db, input, now, map[string]any{"amount_from_hour": reminderTime(12, 1, 0, 0).Unix()})
	testTarget := "/api/receivable_bill/reminders/" + strconv.Itoa(reminder.Id) + "/test"

	result, body := reminderCall[[]service.ReminderChannelResult](t, http.MethodPost, testTarget, "", reminder.Id, SendReceivableBillReminderTest)
	require.True(t, result.Success, body)
	require.Len(t, result.Data, 2)
	assert.Equal(t, model.ReminderStatusSuccess, result.Data[0].Status)
	assert.Equal(t, model.ReminderStatusSuccess, result.Data[1].Status)
	assert.Len(t, calls(), 1)
	require.Len(t, sentEmails(), 1)
	assert.Contains(t, sentEmails()[0].Content, "Reminder")
	stored := storedReminder(t, db, reminder.Id)
	assert.Empty(t, stored.LastNotifyKind, "a test send is not the reminder's last notice")
	assert.Zero(t, stored.LastNotifiedAt)
	assert.Equal(t, reminderTime(12, 1, 0, 0).Unix(), stored.AmountFromHour, "a test send moves no cursor")

	list, body := reminderCall[[]reminderView](t, http.MethodGet, "/api/receivable_bill/reminders", "", 0, GetReceivableBillReminders)
	require.True(t, list.Success, body)
	require.Len(t, list.Data, 1)
	progress := list.Data[0].AmountProgress
	require.NotNil(t, progress)
	assert.Equal(t, int64(2000000), progress.Quota)
	assert.Equal(t, "4.000000", progress.Amount)
	assert.Equal(t, reminderTime(12, 1, 4, 0).Unix(), progress.CheckedEnd)
	assert.False(t, progress.Complete, "the hours from 04:00 to 09:00 have no row yet")

	require.NoError(t, db.Delete(site).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Model(site).Update("deleted_at", nil).Error) })
	result, body = reminderCall[[]service.ReminderChannelResult](t, http.MethodPost, testTarget, "", reminder.Id, SendReceivableBillReminderTest)
	assert.False(t, result.Success, body)
	assert.Equal(t, "The site has been deleted", result.MessageKey)
	assert.Len(t, calls(), 1, "a deleted site sends nothing")
}

func TestDeleteWecomRobotCleansReminders(t *testing.T) {
	db, site := setupReceivableBillReminderTest(t)
	now := time.Now().In(model.ReceivableBillLocation)
	robot1 := createWecomRobot(t, "One", "wecom-one-key-0001", "zh-CN", true)
	robot2 := createWecomRobot(t, "Two", "wecom-two-key-0001", "zh-CN", true)
	robot3 := createWecomRobot(t, "Idle", "wecom-idle-key-0001", "zh-CN", true)
	create := func(name string, robots ...int) *model.ReceivableBillReminder {
		t.Helper()
		input := validReminderInput(site.Id)
		input.Name, input.EmailRecipients, input.WecomRobotIds = name, nil, robots
		reminder, err := model.CreateReceivableBillReminder(input, now)
		require.NoError(t, err)
		return reminder
	}
	onlyOne := create("only-one", robot1.Id)
	both := create("both", robot1.Id, robot2.Id)
	other := create("other", robot2.Id)
	storedIds := func(id int) []int {
		t.Helper()
		reminder := storedReminder(t, db, id)
		ids, err := reminder.WecomRobotIdList()
		require.NoError(t, err)
		return ids
	}

	count, err := model.CountRemindersUsingWecomRobot(robot1.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
	count, err = model.CountRemindersUsingWecomRobot(robot3.Id)
	require.NoError(t, err)
	assert.Zero(t, count)

	deleted, affected, err := model.DeleteWecomRobot(robot1.Id)
	require.NoError(t, err)
	assert.Equal(t, robot1.Id, deleted.Id)
	assert.Equal(t, int64(2), affected)
	assert.Empty(t, storedIds(onlyOne.Id), "the reminder is kept with an empty list")
	assert.Equal(t, []int{robot2.Id}, storedIds(both.Id))
	assert.Equal(t, []int{robot2.Id}, storedIds(other.Id))
	assert.Equal(t, `[]`, storedReminder(t, db, onlyOne.Id).WecomRobotIds)

	// A robot nobody uses changes nothing.
	before := storedReminder(t, db, both.Id)
	_, affected, err = model.DeleteWecomRobot(robot3.Id)
	require.NoError(t, err)
	assert.Zero(t, affected)
	assert.Equal(t, before, storedReminder(t, db, both.Id))

	// A missing robot reports not found and touches no reminder.
	_, _, err = model.DeleteWecomRobot(robot1.Id)
	assert.ErrorIs(t, err, model.ErrWecomRobotNotFound)
	assert.Equal(t, before, storedReminder(t, db, both.Id))
}

func TestDeleteWecomRobotHandlerReportsAffectedReminders(t *testing.T) {
	_, site := setupReceivableBillReminderTest(t)
	robot := createWecomRobot(t, "One", "wecom-one-key-0001", "zh-CN", true)
	input := validReminderInput(site.Id)
	input.EmailRecipients, input.WecomRobotIds = nil, []int{robot.Id}
	_, err := model.CreateReceivableBillReminder(input, time.Now().In(model.ReceivableBillLocation))
	require.NoError(t, err)

	id := strconv.Itoa(robot.Id)
	result, raw := wecomRobotCall[struct {
		AffectedReminders int64 `json:"affected_reminders"`
	}](t, http.MethodDelete, "/api/wecom_robot/"+id, "", gin.Params{{Key: "id", Value: id}}, DeleteWecomRobot)
	require.True(t, result.Success, raw)
	assert.Equal(t, int64(1), result.Data.AffectedReminders)

	var log model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "wecom_robot.delete").First(&log).Error)
	require.NotNil(t, log.Other.Op)
	logged, err := common.Marshal(log.Other.Op.Params["affected_reminders"])
	require.NoError(t, err)
	assert.JSONEq(t, `1`, string(logged))
}
