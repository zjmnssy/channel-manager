package service

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

// reminderLang is the language of every receivable bill reminder: only Simplified Chinese is wanted.
const reminderLang = "zh-CN"

// reminderMaxDetailDays is how many daily rows a cycle reminder lists before it only states the count.
const reminderMaxDetailDays = 62

// ReminderMessage is one reminder in the two forms it is sent: an email subject and HTML body,
// and a WeCom Markdown body.
type ReminderMessage struct {
	Subject  string
	HTML     string
	Markdown string
}

// ReminderDayAmount is one synced day of a cycle reminder; Date is YYYYMMDD.
type ReminderDayAmount struct {
	Date         int
	Quota        int64
	QuotaPerUnit int64
}

// SanitizeReminderText removes control characters and U+2028/U+2029 from text that comes from outside
// before it goes into a message. WeCom refuses content that holds such characters (errcode 40033), and
// a line break in a site name would split the heading line. Cutting a message to the WeCom length limit
// is TruncateWecomContent's job, not this one's.
func SanitizeReminderText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
}

func reminderText(key string, args ...map[string]any) string {
	return i18n.Translate(reminderLang, key, args...)
}

// reminderDate formats YYYYMMDD as YYYY-MM-DD.
func reminderDate(date int) string {
	return fmt.Sprintf("%04d-%02d-%02d", date/10000, date/100%100, date%100)
}

// reminderSummary writes the heading and the label/value rows both forms start with.
func reminderSummary(md, body *strings.Builder, subject string, rows [][2]string) {
	md.WriteString("**" + subject + "**\n")
	body.WriteString("<h3>" + html.EscapeString(subject) + "</h3>\n<table>\n")
	for _, row := range rows {
		md.WriteString("> " + row[0] + "：" + row[1] + "\n")
		body.WriteString("<tr><td>" + html.EscapeString(row[0]) + "</td><td>" + html.EscapeString(row[1]) + "</td></tr>\n")
	}
	body.WriteString("</table>\n")
}

// BuildAmountReminderMessage builds the reminder for a site whose spending from..to (hours, closed-open)
// reached the threshold.
func BuildAmountReminderMessage(siteName string, from, to time.Time, quota, thresholdQuota, quotaPerUnit int64) ReminderMessage {
	site := SanitizeReminderText(siteName)
	threshold := model.ReceivableAmount(thresholdQuota, quotaPerUnit).StringFixed(2)
	subject := reminderText(i18n.MsgReceivableBillReminderSubjectAmount, map[string]any{"Site": site, "Threshold": threshold})
	const hourLayout = "2006-01-02 15:04"
	period := from.In(model.ReceivableBillLocation).Format(hourLayout) + " ~ " + to.In(model.ReceivableBillLocation).Format(hourLayout)

	var md, body strings.Builder
	reminderSummary(&md, &body, subject, [][2]string{
		{reminderText(i18n.MsgReceivableBillReminderSite), site},
		{reminderText(i18n.MsgReceivableBillReminderPeriod), period},
		{reminderText(i18n.MsgReceivableBillReminderAmountTotal), "$" + model.ReceivableAmount(quota, quotaPerUnit).StringFixed(6)},
		{reminderText(i18n.MsgReceivableBillReminderThreshold), "$" + threshold},
	})
	return ReminderMessage{Subject: subject, HTML: body.String(), Markdown: strings.TrimRight(md.String(), "\n")}
}

// BuildCycleReminderMessage builds the reminder for a cycle bill. from..to is closed-open, so the last
// day shown is the one before to. The total and the missing dates come before the daily rows: WeCom cuts
// a long message at its end, and what is lost should be the details.
func BuildCycleReminderMessage(siteName string, from, to time.Time, days []ReminderDayAmount, missing []int) ReminderMessage {
	site := SanitizeReminderText(siteName)
	first := from.In(model.ReceivableBillLocation).Format(time.DateOnly)
	last := to.In(model.ReceivableBillLocation).AddDate(0, 0, -1).Format(time.DateOnly)
	subject := reminderText(i18n.MsgReceivableBillReminderSubjectCycle, map[string]any{"Site": site, "From": first, "To": last})

	sum := decimal.Zero
	for _, day := range days {
		sum = sum.Add(model.ReceivableAmount(day.Quota, day.QuotaPerUnit))
	}
	var md, body strings.Builder
	reminderSummary(&md, &body, subject, [][2]string{
		{reminderText(i18n.MsgReceivableBillReminderSite), site},
		{reminderText(i18n.MsgReceivableBillReminderBillPeriod), first + " ~ " + last},
		{reminderText(i18n.MsgReceivableBillReminderTotal), "$" + sum.StringFixed(6)},
	})

	if len(missing) > 0 {
		dates := make([]string, len(missing))
		for i, date := range missing {
			dates[i] = reminderDate(date)
		}
		note := reminderText(i18n.MsgReceivableBillReminderMissing, map[string]any{"Dates": strings.Join(dates, "、")})
		md.WriteString("<font color=\"warning\">" + note + "</font>\n")
		body.WriteString("<p style=\"color:#d97706\">" + html.EscapeString(note) + "</p>\n")
	}

	detailTitle := reminderText(i18n.MsgReceivableBillReminderDetailTitle)
	md.WriteString("**" + detailTitle + "**\n")
	body.WriteString("<h4>" + html.EscapeString(detailTitle) + "</h4>\n")
	if len(days) > reminderMaxDetailDays {
		omitted := reminderText(i18n.MsgReceivableBillReminderDetailOmitted, map[string]any{"Count": len(days)})
		md.WriteString(omitted + "\n")
		body.WriteString("<p>" + html.EscapeString(omitted) + "</p>\n")
	} else {
		body.WriteString("<table>\n<tr><th>" + html.EscapeString(reminderText(i18n.MsgReceivableBillReminderColumnDate)) +
			"</th><th>" + html.EscapeString(reminderText(i18n.MsgReceivableBillReminderColumnAmount)) + "</th></tr>\n")
		for _, day := range days {
			date := reminderDate(day.Date)
			amount := "$" + model.ReceivableAmount(day.Quota, day.QuotaPerUnit).StringFixed(6)
			md.WriteString("> " + date + "：" + amount + "\n")
			body.WriteString("<tr><td>" + date + "</td><td>" + amount + "</td></tr>\n")
		}
		body.WriteString("</table>\n")
	}
	return ReminderMessage{Subject: subject, HTML: body.String(), Markdown: strings.TrimRight(md.String(), "\n")}
}
