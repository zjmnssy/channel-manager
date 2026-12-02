package model

import (
	"slices"
	"time"
)

// reminderCycleLookbackDays covers the worst case: a monthly cycle with only day 31 selected
// goes from 30 April to 31 May and the like, never more than 62 days between two boundaries.
const reminderCycleLookbackDays = 62

// ReminderCycleBoundaryAtOrBefore returns the latest cycle boundary (Beijing midnight) that
// is not after at, counting the midnight that starts at's own day. For a week cycle days are
// 1 (Monday) to 7 (Sunday); for a month cycle they are 1 to 31, and a day the month does not
// have falls on the month's last day. It reports false when days is empty or cycleType is
// not a known cycle.
func ReminderCycleBoundaryAtOrBefore(cycleType string, days []int, at time.Time) (time.Time, bool) {
	if len(days) == 0 || (cycleType != ReminderCycleWeek && cycleType != ReminderCycleMonth) {
		return time.Time{}, false
	}
	at = at.In(ReceivableBillLocation)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, ReceivableBillLocation)
	for range reminderCycleLookbackDays {
		if cycleType == ReminderCycleWeek {
			weekday := int(day.Weekday())
			if weekday == 0 {
				weekday = 7
			}
			if slices.Contains(days, weekday) {
				return day, true
			}
		} else {
			// day 0 of next month is the last day of this one
			lastDay := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, ReceivableBillLocation).Day()
			for _, d := range days {
				if min(d, lastDay) == day.Day() {
					return day, true
				}
			}
		}
		day = day.AddDate(0, 0, -1)
	}
	return time.Time{}, false
}
