package service

import (
	"time"

	"github.com/QuantumNous/new-api/model"
)

// ReminderAmountAccrual is the quota accrued over the hours checked from FromHour on.
// CheckedEnd is the start of the first hour not checked (a gap, or the hour after the
// latest due hour); Complete reports that every hour up to the latest due hour was accrued.
type ReminderAmountAccrual struct {
	Quota      int64
	FromHour   int64
	CheckedEnd int64
	Complete   bool
}

// AccrueReminderAmount sums the successful hourly quota of a site from fromHour (Unix
// seconds of a whole hour) up to the latest hour due at now. It stops at the first hour that
// is not successful (not generated, retrying or failed) and never counts a missing hour as 0.
func AccrueReminderAmount(siteID int, fromHour int64, now time.Time) (ReminderAmountAccrual, error) {
	end := receivableLatestBillHour(now).Unix() + int64(time.Hour/time.Second)
	hours, err := model.ListSuccessfulReceivableBillHours([]int{siteID}, fromHour, end)
	if err != nil {
		return ReminderAmountAccrual{}, err
	}
	accrual := ReminderAmountAccrual{FromHour: fromHour, CheckedEnd: fromHour}
	for _, hour := range hours {
		if hour.BillHour != accrual.CheckedEnd {
			break
		}
		accrual.Quota += hour.Quota
		accrual.CheckedEnd += int64(time.Hour / time.Second)
	}
	accrual.Complete = accrual.CheckedEnd >= end
	return accrual, nil
}

// ReminderCycleBills reads the daily bills of the site in [from, to) in one query. Days are the
// successful bills with their amounts, by date; missing lists the dates (YYYYMMDD) whose bill is
// not successful; ready reports whether every day has a result. A failed bill counts as a result
// but is listed; a retrying bill, or a day with no bill yet, is still awaited. Days before the
// site's bill start date never get a bill and are ignored.
//
// The detail rows and the missing dates come from the same read, so they always cover the days
// between them: read apart, a bill that changed in between would be counted and named as
// missing at once, or be in neither and drop out of the total unsaid.
func ReminderCycleBills(siteID int, from, to time.Time) (ready bool, days []ReminderDayAmount, missing []int, err error) {
	var startDates []int
	if err = model.DB.Model(&model.ThirdPartySite{}).Where("id = ?", siteID).Pluck("bill_start_date", &startDates).Error; err != nil {
		return false, nil, nil, err
	}
	billStart := 0
	if len(startDates) > 0 {
		billStart = startDates[0]
	}
	fromDate, toDate := model.ReceivableBillDate(from), model.ReceivableBillDate(to)
	var bills []model.ReceivableBill
	err = model.DB.Select("bill_date", "status", "quota", "quota_per_unit").
		Where("site_id = ? AND bill_date >= ? AND bill_date < ?", siteID, fromDate, toDate).
		Order("bill_date").Find(&bills).Error
	if err != nil {
		return false, nil, nil, err
	}
	statuses := make(map[int]string, len(bills))
	for _, bill := range bills {
		statuses[bill.BillDate] = bill.Status
		if bill.Status == model.ReceivableBillStatusSuccess {
			days = append(days, ReminderDayAmount{Date: bill.BillDate, Quota: bill.Quota, QuotaPerUnit: bill.QuotaPerUnit})
		}
	}
	ready = true
	for day := receivableBeijingDay(from); day.Before(to); day = day.AddDate(0, 0, 1) {
		date := model.ReceivableBillDate(day)
		if date < billStart {
			continue
		}
		switch statuses[date] {
		case model.ReceivableBillStatusSuccess:
		case model.ReceivableBillStatusFailed:
			missing = append(missing, date)
		default:
			ready = false
			missing = append(missing, date)
		}
	}
	return ready, days, missing, nil
}
