package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// reminderView is a reminder as the console sees it. The recipients are returned whole so
// the edit dialog can fill them in; robots are only ids, never addresses or keys.
type reminderView struct {
	model.ReceivableBillReminder
	SiteName        string   `json:"site_name"`
	SiteDeleted     bool     `json:"site_deleted"`
	SiteDisabled    bool     `json:"site_disabled"`
	EmailRecipients []string `json:"email_recipients"`
	WecomRobotIds   []int    `json:"wecom_robot_ids"`
	CycleDays       []int    `json:"cycle_days"`
	// AmountThreshold is in US dollars; empty when the amount reminder has no threshold.
	AmountThreshold string `json:"amount_threshold"`
	// AmountProgress is how far the amount total has got, and is nil where there is no total
	// to show: the amount reminder is off, the reminder is disabled, the site has been deleted,
	// or the reminder has no amount start hour, whose total would read every hour the site
	// ever had (the scan skips such a reminder too).
	AmountProgress *reminderAmountProgress `json:"amount_progress"`
	// LastNotifyDetail is how each channel of the last notice ended, nil when there is none.
	LastNotifyDetail []service.ReminderChannelResult `json:"last_notify_detail"`
}

// reminderAmountProgress is how far the amount total of a reminder has got, so the console
// can show why a notice has not gone out yet.
type reminderAmountProgress struct {
	// Quota is the quota totalled since the reminder's amount start.
	Quota int64 `json:"quota"`
	// Amount is Quota in US dollars, before discount.
	Amount string `json:"amount"`
	// FromHour is the hour the total counts from; CheckedEnd is the first hour not counted.
	FromHour   int64 `json:"from_hour"`
	CheckedEnd int64 `json:"checked_end"`
	// Complete reports that every hour due was counted. False means an hour is still being
	// synced or has failed, and the total stops before it.
	Complete bool `json:"complete"`
}

// newReminderView builds the console view of a reminder. A JSON column that cannot be parsed is
// logged and shown empty, so one broken row cannot take the whole list down with it.
func newReminderView(reminder *model.ReceivableBillReminder, sites map[int]model.ReceivableBillSiteOption, now time.Time) (reminderView, error) {
	view := reminderView{ReceivableBillReminder: *reminder}
	site := sites[reminder.SiteId]
	view.SiteName, view.SiteDeleted, view.SiteDisabled = site.Name, site.Deleted, site.Disabled
	unreadable := func(column string, err error) {
		common.SysError(common.LogText("bill reminder #%d has an unreadable %s column, it is shown empty: %v", reminder.Id, column, err))
	}
	var err error
	if view.EmailRecipients, err = reminder.EmailList(); err != nil {
		unreadable("email_recipients", err)
		view.EmailRecipients = []string{}
	}
	if view.WecomRobotIds, err = reminder.WecomRobotIdList(); err != nil {
		unreadable("wecom_robot_ids", err)
		view.WecomRobotIds = []int{}
	}
	if view.CycleDays, err = reminder.CycleDayList(); err != nil {
		unreadable("cycle_days", err)
		view.CycleDays = []int{}
	}
	if reminder.AmountThresholdQuota > 0 {
		view.AmountThreshold = decimal.NewFromInt(reminder.AmountThresholdQuota).
			Div(decimal.NewFromInt(model.ReceivableBillQuotaPerUnit)).String()
	}
	if reminder.LastNotifyDetail != "" {
		if err := common.UnmarshalJsonStr(reminder.LastNotifyDetail, &view.LastNotifyDetail); err != nil {
			unreadable("last_notify_detail", err)
			view.LastNotifyDetail = nil
		}
	}
	if reminder.AmountEnabled && reminder.Enabled && reminder.AmountFromHour != 0 && !view.SiteDeleted {
		accrual, err := service.AccrueReminderAmount(reminder.SiteId, reminder.AmountFromHour, now)
		if err != nil {
			return view, err
		}
		view.AmountProgress = &reminderAmountProgress{
			Quota:      accrual.Quota,
			Amount:     model.ReceivableAmount(accrual.Quota, model.ReceivableBillQuotaPerUnit).StringFixed(6),
			FromHour:   accrual.FromHour,
			CheckedEnd: accrual.CheckedEnd,
			Complete:   accrual.Complete,
		}
	}
	return view, nil
}

// reminderSiteMap returns every site, deleted ones included, by id.
func reminderSiteMap() (map[int]model.ReceivableBillSiteOption, error) {
	options, err := model.ListReceivableBillSiteOptions()
	if err != nil {
		return nil, err
	}
	sites := make(map[int]model.ReceivableBillSiteOption, len(options))
	for _, option := range options {
		sites[option.Id] = option
	}
	return sites, nil
}

// respondReminderView answers with one reminder and its current site name.
func respondReminderView(c *gin.Context, reminder *model.ReceivableBillReminder) {
	sites, err := reminderSiteMap()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	view, err := newReminderView(reminder, sites, time.Now().In(model.ReceivableBillLocation))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

// recordReminderAudit records a create, edit, delete, switch or test of a reminder,
// successes and failures alike, and marks the request as logged so the fallback audit
// skips it. The params never carry the recipients.
func recordReminderAudit(c *gin.Context, action string, params model.AuditFields, success bool) {
	content := auditContentEN(action, params)
	if !success {
		content = "Failed to change the bill reminder"
		if action == "receivable_bill_reminder.test" {
			content = "Failed to send the bill reminder test"
		}
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, params,
		auditOperatorInfo(c), &model.AuditRequestInfo{
			Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success,
		}, c)
	markAuditLogged(c)
}

// respondReminderError answers a validation failure with the offending field, a missing
// reminder as "Reminder does not exist", an edit of a reminder whose site has been deleted as
// "The site has been deleted", and any other error as a plain API error.
func respondReminderError(c *gin.Context, err error) {
	var fieldErr *model.ReceivableBillReminderFieldError
	if errors.As(err, &fieldErr) {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(fieldErr.Message), gin.H{"field": fieldErr.Field})
		return
	}
	if errors.Is(err, model.ErrReceivableBillReminderNotFound) {
		common.ApiErrorT(c, "Reminder does not exist")
		return
	}
	if errors.Is(err, model.ErrReceivableBillSiteDeleted) {
		common.ApiErrorT(c, model.ErrReceivableBillSiteDeleted.Error())
		return
	}
	common.ApiError(c, err)
}

func GetReceivableBillReminders(c *gin.Context) {
	reminders, err := model.ListReceivableBillReminders()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	sites, err := reminderSiteMap()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	now := time.Now().In(model.ReceivableBillLocation)
	views := make([]reminderView, 0, len(reminders))
	for _, reminder := range reminders {
		view, err := newReminderView(reminder, sites, now)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		views = append(views, view)
	}
	common.ApiSuccess(c, views)
}

func CreateReceivableBillReminder(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordReminderAudit(c, "receivable_bill_reminder.create", params, success) }()

	var input model.ReceivableBillReminderInput
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	params["site_id"] = input.SiteId
	reminder, err := model.CreateReceivableBillReminder(input, time.Now().In(model.ReceivableBillLocation))
	if err != nil {
		respondReminderError(c, err)
		return
	}
	success = true
	params["reminder_id"], params["name"] = reminder.Id, reminder.Name
	respondReminderView(c, reminder)
}

func UpdateReceivableBillReminder(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordReminderAudit(c, "receivable_bill_reminder.update", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["reminder_id"] = id
	var input model.ReceivableBillReminderInput
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	reminder, err := model.UpdateReceivableBillReminder(id, input, time.Now().In(model.ReceivableBillLocation))
	if err != nil {
		respondReminderError(c, err)
		return
	}
	success = true
	params["name"], params["site_id"] = reminder.Name, reminder.SiteId
	respondReminderView(c, reminder)
}

func DeleteReceivableBillReminder(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordReminderAudit(c, "receivable_bill_reminder.delete", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["reminder_id"] = id
	reminder, err := model.DeleteReceivableBillReminder(id)
	if err != nil {
		respondReminderError(c, err)
		return
	}
	success = true
	params["name"], params["site_id"] = reminder.Name, reminder.SiteId
	common.ApiSuccess(c, nil)
}

func SetReceivableBillReminderEnabled(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordReminderAudit(c, "receivable_bill_reminder.set_enabled", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["reminder_id"] = id
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if err := common.DecodeJson(c.Request.Body, &input); err != nil || input.Enabled == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	reminder, err := model.SetReceivableBillReminderEnabled(id, *input.Enabled, time.Now().In(model.ReceivableBillLocation))
	if err != nil {
		respondReminderError(c, err)
		return
	}
	success = true
	params["name"], params["site_id"], params["enabled"] = reminder.Name, reminder.SiteId, reminder.Enabled
	respondReminderView(c, reminder)
}

// SendReceivableBillReminderTest sends one sample notice through every channel of the
// reminder and answers with how each of them ended, successes and failures alike. The
// reminder's own state is left alone: no cursor moves and the last notice stays as it is.
func SendReceivableBillReminderTest(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordReminderAudit(c, "receivable_bill_reminder.test", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["reminder_id"] = id
	reminder, err := model.GetReceivableBillReminder(id)
	if err != nil {
		respondReminderError(c, err)
		return
	}
	params["name"], params["site_id"] = reminder.Name, reminder.SiteId
	sites, err := reminderSiteMap()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if site, known := sites[reminder.SiteId]; !known || site.Deleted {
		common.ApiErrorT(c, model.ErrReceivableBillSiteDeleted.Error())
		return
	}
	// A channel that failed is part of the answer, not an error: the dialog shows each one.
	results := service.SendReminderTest(reminder)
	success = true
	common.ApiSuccess(c, results)
}
