package model

import (
	"errors"
	"maps"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	ReminderCycleWeek  = "week"
	ReminderCycleMonth = "month"

	ReminderModeConcurrent = "concurrent"
	ReminderModeExclusive  = "exclusive"

	ReminderNotifyAmount       = "amount"
	ReminderNotifyCycle        = "cycle"
	ReminderNotifyCycleSkipped = "cycle_skipped"

	ReminderStatusSuccess = "success"
	ReminderStatusPartial = "partial"
	ReminderStatusFailed  = "failed"
	ReminderStatusSkipped = "skipped"

	// ReminderEmailMaxRecipients is the most email recipients one reminder may have.
	ReminderEmailMaxRecipients = 20
	// ReminderNameMaxLength is the most characters a reminder name may have.
	ReminderNameMaxLength = 64
	// reminderThresholdMaxUSD is the largest amount threshold, in US dollars.
	reminderThresholdMaxUSD = 100000000
)

var ErrReceivableBillReminderNotFound = errors.New("Reminder does not exist")

// ReceivableBillReminder reminds by email and WeCom robots when a third-party site's
// consumption passes an amount, or on fixed days of a week or month.
// The JSON columns are read through CycleDayList, EmailList and WecomRobotIdList.
type ReceivableBillReminder struct {
	Id                   int    `json:"id"`
	SiteId               int    `json:"site_id" gorm:"not null;index:idx_receivable_bill_reminders_site_id"`
	Name                 string `json:"name" gorm:"size:64;not null"`
	AmountEnabled        bool   `json:"amount_enabled" gorm:"not null"`
	AmountThresholdQuota int64  `json:"amount_threshold_quota"`
	CycleEnabled         bool   `json:"cycle_enabled" gorm:"not null"`
	CycleType            string `json:"cycle_type" gorm:"size:16"`
	CycleDays            string `json:"-" gorm:"type:text"`
	CombineMode          string `json:"combine_mode" gorm:"size:16;not null"`
	EmailRecipients      string `json:"-" gorm:"type:text"`
	WecomRobotIds        string `json:"-" gorm:"type:text"`
	Enabled              bool   `json:"enabled" gorm:"not null"`
	// AmountFromHour is the first hour (Unix seconds) the next amount total counts from.
	AmountFromHour int64 `json:"amount_from_hour"`
	// CycleEnd is the cycle boundary handled so far (Beijing midnight, Unix seconds); 0 means not set yet.
	CycleEnd          int64  `json:"cycle_end"`
	AmountSentInCycle bool   `json:"amount_sent_in_cycle" gorm:"not null"`
	LastNotifiedAt    int64  `json:"last_notified_at"`
	LastNotifyKind    string `json:"last_notify_kind" gorm:"size:16"`
	LastNotifyStatus  string `json:"last_notify_status" gorm:"size:16"`
	LastNotifyDetail  string `json:"-" gorm:"type:text"`
	LeaseUntil        int64  `json:"-"`
	CreatedTime       int64  `json:"created_time"`
	UpdatedTime       int64  `json:"updated_time"`
}

func (ReceivableBillReminder) TableName() string { return "receivable_bill_reminders" }

type ReceivableBillReminderInput struct {
	Name          string `json:"name"`
	SiteId        int    `json:"site_id"`
	AmountEnabled bool   `json:"amount_enabled"`
	// AmountThreshold is a decimal string in US dollars.
	AmountThreshold string   `json:"amount_threshold"`
	CycleEnabled    bool     `json:"cycle_enabled"`
	CycleType       string   `json:"cycle_type"`
	CycleDays       []int    `json:"cycle_days"`
	CombineMode     string   `json:"combine_mode"`
	EmailRecipients []string `json:"email_recipients"`
	WecomRobotIds   []int    `json:"wecom_robot_ids"`
	// Enabled nil means enabled when creating.
	Enabled *bool `json:"enabled"`
}

// ReceivableBillReminderFieldError reports the request field that failed validation.
// Field is the request field name; Message is the English message key.
type ReceivableBillReminderFieldError struct{ Field, Message string }

func (e *ReceivableBillReminderFieldError) Error() string { return e.Message }

// ParseReminderThreshold converts an amount in US dollars to quota. It accepts up to 2
// decimal places and amounts above 0 up to 100,000,000.
func ParseReminderThreshold(raw string) (int64, error) {
	amount, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil || !amount.IsPositive() || amount.Exponent() < -2 || amount.GreaterThan(decimal.NewFromInt(reminderThresholdMaxUSD)) {
		return 0, &ReceivableBillReminderFieldError{Field: "amount_threshold", Message: "Amount threshold must be above 0 and at most 100000000, with up to 2 decimal places"}
	}
	return amount.Mul(decimal.NewFromInt(ReceivableBillQuotaPerUnit)).IntPart(), nil
}

func (r *ReceivableBillReminder) CycleDayList() ([]int, error) {
	var days []int
	if err := common.UnmarshalJsonStr(r.CycleDays, &days); err != nil {
		return nil, err
	}
	return days, nil
}

func (r *ReceivableBillReminder) EmailList() ([]string, error) {
	var emails []string
	if err := common.UnmarshalJsonStr(r.EmailRecipients, &emails); err != nil {
		return nil, err
	}
	return emails, nil
}

func (r *ReceivableBillReminder) WecomRobotIdList() ([]int, error) {
	var ids []int
	if err := common.UnmarshalJsonStr(r.WecomRobotIds, &ids); err != nil {
		return nil, err
	}
	return ids, nil
}

// normalizeReminderInput validates a create request and returns the row to store,
// without the cursors and timestamps.
func normalizeReminderInput(input ReceivableBillReminderInput) (*ReceivableBillReminder, error) {
	fieldErr := func(field, message string) error {
		return &ReceivableBillReminderFieldError{Field: field, Message: message}
	}
	name := strings.TrimSpace(input.Name)
	nameLen := utf8.RuneCountInString(name)
	if nameLen == 0 {
		return nil, fieldErr("name", "Reminder name is required")
	}
	if nameLen > ReminderNameMaxLength {
		return nil, fieldErr("name", "Reminder name must not exceed 64 characters")
	}
	reminder := &ReceivableBillReminder{Name: name, SiteId: input.SiteId, CombineMode: ReminderModeConcurrent}

	if !input.AmountEnabled && !input.CycleEnabled {
		return nil, fieldErr("amount_enabled", "Enable at least one of the amount reminder and the cycle reminder")
	}
	if input.AmountEnabled {
		quota, err := ParseReminderThreshold(input.AmountThreshold)
		if err != nil {
			return nil, err
		}
		reminder.AmountEnabled, reminder.AmountThresholdQuota = true, quota
	}

	cycleDays := []int{}
	if input.CycleEnabled {
		maxDay := 0
		switch input.CycleType {
		case ReminderCycleWeek:
			maxDay = 7
		case ReminderCycleMonth:
			maxDay = 31
		default:
			return nil, fieldErr("cycle_type", "Cycle type must be week or month")
		}
		if len(input.CycleDays) == 0 {
			return nil, fieldErr("cycle_days", "Select at least one reminder day")
		}
		for _, day := range input.CycleDays {
			if day < 1 || day > maxDay {
				return nil, fieldErr("cycle_days", "Reminder day is out of range")
			}
		}
		cycleDays = slices.Clone(input.CycleDays)
		slices.Sort(cycleDays)
		cycleDays = slices.Compact(cycleDays)
		reminder.CycleEnabled, reminder.CycleType = true, input.CycleType
	}

	if input.AmountEnabled && input.CycleEnabled {
		if input.CombineMode != ReminderModeConcurrent && input.CombineMode != ReminderModeExclusive {
			return nil, fieldErr("combine_mode", "Combine mode must be concurrent or exclusive")
		}
		reminder.CombineMode = input.CombineMode
	}

	emails := []string{}
	for _, raw := range input.EmailRecipients {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		address, err := mail.ParseAddress(raw)
		if err != nil {
			return nil, fieldErr("email_recipients", "Email address is invalid")
		}
		if !slices.ContainsFunc(emails, func(e string) bool { return strings.EqualFold(e, address.Address) }) {
			emails = append(emails, address.Address)
		}
	}
	if len(emails) > ReminderEmailMaxRecipients {
		return nil, fieldErr("email_recipients", "At most 20 email recipients are allowed")
	}
	robotIds := []int{}
	for _, id := range input.WecomRobotIds {
		if id <= 0 {
			return nil, fieldErr("wecom_robot_ids", "Robot is invalid")
		}
		if !slices.Contains(robotIds, id) {
			robotIds = append(robotIds, id)
		}
	}
	if len(emails) == 0 && len(robotIds) == 0 {
		return nil, fieldErr("email_recipients", "Select at least one notification channel")
	}

	columns := [3]*string{&reminder.CycleDays, &reminder.EmailRecipients, &reminder.WecomRobotIds}
	for i, value := range []any{cycleDays, emails, robotIds} {
		data, err := common.Marshal(value)
		if err != nil {
			return nil, err
		}
		*columns[i] = string(data)
	}
	return reminder, nil
}

func ListReceivableBillReminders() ([]*ReceivableBillReminder, error) {
	var reminders []*ReceivableBillReminder
	if err := DB.Order("id asc").Find(&reminders).Error; err != nil {
		return nil, err
	}
	return reminders, nil
}

// reminderRobotRows returns the id and robot list of every reminder that lists robotID,
// judged in Go so that no database-specific JSON operator is needed. A reminder whose list
// cannot be parsed lists no robot.
func reminderRobotRows(tx *gorm.DB, robotID int) ([]*ReceivableBillReminder, error) {
	var reminders []*ReceivableBillReminder
	if err := tx.Select("id", "wecom_robot_ids").Order("id asc").Find(&reminders).Error; err != nil {
		return nil, err
	}
	return slices.DeleteFunc(reminders, func(r *ReceivableBillReminder) bool {
		ids, err := r.WecomRobotIdList()
		return err != nil || !slices.Contains(ids, robotID)
	}), nil
}

// CountRemindersUsingWecomRobot returns how many reminders send to the robot.
func CountRemindersUsingWecomRobot(robotID int) (int64, error) {
	reminders, err := reminderRobotRows(DB, robotID)
	if err != nil {
		return 0, err
	}
	return int64(len(reminders)), nil
}

// RemoveWecomRobotFromReminders drops the robot from the list of every reminder that has it
// and returns how many reminders had it. A reminder left with no robot is kept with an empty
// list: its next notice fails with no available channel instead of the reminder vanishing.
// Run it in the transaction that deletes the robot.
func RemoveWecomRobotFromReminders(tx *gorm.DB, robotID int) (int64, error) {
	reminders, err := reminderRobotRows(lockForUpdate(tx), robotID)
	if err != nil {
		return 0, err
	}
	now := common.GetTimestamp()
	for _, reminder := range reminders {
		ids, err := reminder.WecomRobotIdList()
		if err != nil {
			return 0, err
		}
		ids = slices.DeleteFunc(ids, func(id int) bool { return id == robotID })
		data, err := common.Marshal(ids)
		if err != nil {
			return 0, err
		}
		err = tx.Model(&ReceivableBillReminder{}).Where("id = ?", reminder.Id).
			Updates(map[string]any{"wecom_robot_ids": string(data), "updated_time": now}).Error
		if err != nil {
			return 0, err
		}
	}
	return int64(len(reminders)), nil
}

func GetReceivableBillReminder(id int) (*ReceivableBillReminder, error) {
	var reminder ReceivableBillReminder
	if err := DB.First(&reminder, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrReceivableBillReminderNotFound
		}
		return nil, err
	}
	return &reminder, nil
}

// ErrReminderCycleBoundary means a reminder with the cycle reminder on has no cycle
// boundary before now. CycleEnd 0 tells the scan that something is wrong, so it must
// never be stored for such a reminder.
var ErrReminderCycleBoundary = errors.New("Reminder cycle boundary cannot be calculated")

// reminderCycleEndAt returns the cycle boundary (Unix seconds) the cycle cursor of r starts
// from at now: the latest boundary at or before now.
func reminderCycleEndAt(r *ReceivableBillReminder, now time.Time) (int64, error) {
	days, err := r.CycleDayList()
	if err != nil {
		return 0, err
	}
	boundary, ok := ReminderCycleBoundaryAtOrBefore(r.CycleType, days, now)
	if !ok {
		return 0, ErrReminderCycleBoundary
	}
	return boundary.Unix(), nil
}

// lockReminderWecomRobots locks the robots reminder sends to, and fails with a field error when
// any of them no longer exists: the robot list of an open dialog may be stale, and saving it as
// it is would bring back a robot another tab has just deleted. Holding the locks until the save
// commits keeps DeleteWecomRobot waiting, so the deletion then finds the saved reminder and
// takes the robot out of it.
//
// Run it in a transaction begun on wecomRobotDB(), which keeps the robot query out of the SQL
// log like every other query on the robots. Rows are locked in id order, the same in every save.
func lockReminderWecomRobots(tx *gorm.DB, reminder *ReceivableBillReminder) error {
	ids, err := reminder.WecomRobotIdList()
	if err != nil || len(ids) == 0 {
		return err
	}
	// Selecting the ids, not counting them: PostgreSQL refuses FOR UPDATE with an aggregate.
	var found []int
	if err := lockForUpdate(tx).Model(&WecomRobot{}).Where("id IN ?", ids).Order("id").Pluck("id", &found).Error; err != nil {
		return err
	}
	if len(found) != len(ids) {
		return &ReceivableBillReminderFieldError{Field: "wecom_robot_ids", Message: "Robot is invalid"}
	}
	return nil
}

// CreateReceivableBillReminder validates and stores a reminder. The amount total starts
// from the hour of now; CycleEnd is the latest cycle boundary before now when the cycle
// reminder is on, otherwise 0.
func CreateReceivableBillReminder(input ReceivableBillReminderInput, now time.Time) (*ReceivableBillReminder, error) {
	reminder, err := normalizeReminderInput(input)
	if err != nil {
		return nil, err
	}
	reminder.Enabled = input.Enabled == nil || *input.Enabled
	reminder.AmountFromHour = now.Truncate(time.Hour).Unix()
	if reminder.CycleEnabled {
		if reminder.CycleEnd, err = reminderCycleEndAt(reminder, now); err != nil {
			return nil, err
		}
	}
	reminder.CreatedTime = common.GetTimestamp()
	reminder.UpdatedTime = reminder.CreatedTime
	err = wecomRobotDB().Transaction(func(tx *gorm.DB) error {
		var siteCount int64
		if err := tx.Model(&ThirdPartySite{}).Where("id = ?", input.SiteId).Count(&siteCount).Error; err != nil {
			return err
		}
		if siteCount == 0 {
			return &ReceivableBillReminderFieldError{Field: "site_id", Message: "The site does not exist"}
		}
		if err := lockReminderWecomRobots(tx, reminder); err != nil {
			return err
		}
		return tx.Create(reminder).Error
	})
	if err != nil {
		return nil, err
	}
	return reminder, nil
}

// DeleteReceivableBillReminder deletes the row for good and returns it.
func DeleteReceivableBillReminder(id int) (*ReceivableBillReminder, error) {
	var reminder ReceivableBillReminder
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&reminder, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrReceivableBillReminderNotFound
			}
			return err
		}
		return tx.Delete(&ReceivableBillReminder{}, id).Error
	})
	if err != nil {
		return nil, err
	}
	return &reminder, nil
}

// UpdateReceivableBillReminder validates the input like a create and replaces the
// configuration fields of the reminder. The site cannot be changed, so input.SiteId is
// ignored, and input.Enabled is ignored too: SetReceivableBillReminderEnabled switches it.
// A reminder whose site has been deleted cannot be edited (ErrReceivableBillSiteDeleted).
//
// The cursors move only where the change would otherwise make the next notice cover a wrong
// range, and the cycle cursor never moves back:
//   - amount reminder turned on, its threshold changed, or its AmountFromHour missing:
//     AmountFromHour is the hour of now
//   - cycle reminder turned on, or its CycleEnd missing: CycleEnd is the latest boundary at or
//     before now, or stays where it is when that is later, and AmountSentInCycle is cleared
//   - combine mode changed: AmountSentInCycle is cleared
//
// Changing the type or the days of a cycle reminder that stays on moves nothing. The next
// cycle notice then runs from the boundary handled last to the next reminder day of the new
// schedule, so it neither repeats a day the last notice had nor leaves one out. Moving the
// cursor to a boundary of the new schedule would do one or the other: an earlier boundary
// sends days again, a later one skips the days in between.
func UpdateReceivableBillReminder(id int, input ReceivableBillReminderInput, now time.Time) (*ReceivableBillReminder, error) {
	// The site is the stored one, so the input is validated without it.
	next, err := normalizeReminderInput(input)
	if err != nil {
		return nil, err
	}
	var updated *ReceivableBillReminder
	err = wecomRobotDB().Transaction(func(tx *gorm.DB) error {
		// The robots are locked before the reminder: DeleteWecomRobot locks a robot and then the
		// reminders, and taking the two in the same order keeps a save and a deletion from
		// deadlocking.
		if err := lockReminderWecomRobots(tx, next); err != nil {
			return err
		}
		var current ReceivableBillReminder
		if err := lockForUpdate(tx).First(&current, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrReceivableBillReminderNotFound
			}
			return err
		}
		var siteCount int64
		if err := tx.Model(&ThirdPartySite{}).Where("id = ?", current.SiteId).Count(&siteCount).Error; err != nil {
			return err
		}
		if siteCount == 0 {
			return ErrReceivableBillSiteDeleted
		}
		changes := map[string]any{
			"Name": next.Name, "AmountEnabled": next.AmountEnabled, "AmountThresholdQuota": next.AmountThresholdQuota,
			"CycleEnabled": next.CycleEnabled, "CycleType": next.CycleType, "CycleDays": next.CycleDays,
			"CombineMode": next.CombineMode, "EmailRecipients": next.EmailRecipients, "WecomRobotIds": next.WecomRobotIds,
			"UpdatedTime": common.GetTimestamp(),
		}
		if next.AmountEnabled && (!current.AmountEnabled || current.AmountFromHour == 0 || next.AmountThresholdQuota != current.AmountThresholdQuota) {
			changes["AmountFromHour"] = now.Truncate(time.Hour).Unix()
		}
		if next.CombineMode != current.CombineMode {
			changes["AmountSentInCycle"] = false
		}
		// A CycleEnd of 0 is a cycle that never started, so it is started like one turned on.
		if next.CycleEnabled && (!current.CycleEnabled || current.CycleEnd == 0) {
			boundary, err := reminderCycleEndAt(next, now)
			if err != nil {
				return err
			}
			// Turned off after a notice went out and on again before the next reminder day, the
			// cycle would otherwise go back over the days that notice had.
			changes["CycleEnd"] = max(boundary, current.CycleEnd)
			changes["AmountSentInCycle"] = false
		}
		if err := tx.Model(&current).Updates(changes).Error; err != nil {
			return err
		}
		updated = &current
		return tx.First(updated, id).Error
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// restartReceivableBillReminderCursors returns the cursor columns a reminder starts over with
// when it is turned on again: the amount total starts from the hour of now, AmountSentInCycle is
// cleared, and when the cycle reminder is on CycleEnd is the latest boundary at or before now, or
// stays where it is when that is later, so the next cycle notice never goes back over days
// already sent.
func restartReceivableBillReminderCursors(reminder *ReceivableBillReminder, now time.Time) (map[string]any, error) {
	changes := map[string]any{
		"AmountFromHour":    now.Truncate(time.Hour).Unix(),
		"AmountSentInCycle": false,
	}
	if reminder.CycleEnabled {
		boundary, err := reminderCycleEndAt(reminder, now)
		if err != nil {
			return nil, err
		}
		changes["CycleEnd"] = max(boundary, reminder.CycleEnd)
	}
	return changes, nil
}

// SetReceivableBillReminderEnabled switches a reminder on or off and returns it. Turning a
// disabled reminder on restarts its cursors like a new reminder, skipping what it would have
// sent while it was off: AmountFromHour is the hour of now, AmountSentInCycle is cleared, and
// when the cycle reminder is on CycleEnd is the latest boundary at or before now, or stays where
// it is when that is later, so the next cycle notice never goes back over days already sent.
// Any other switch leaves the cursors alone.
func SetReceivableBillReminderEnabled(id int, enabled bool, now time.Time) (*ReceivableBillReminder, error) {
	var updated *ReceivableBillReminder
	err := DB.Transaction(func(tx *gorm.DB) error {
		var current ReceivableBillReminder
		if err := lockForUpdate(tx).First(&current, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrReceivableBillReminderNotFound
			}
			return err
		}
		changes := map[string]any{"Enabled": enabled, "UpdatedTime": common.GetTimestamp()}
		if enabled && !current.Enabled {
			cursors, err := restartReceivableBillReminderCursors(&current, now)
			if err != nil {
				return err
			}
			maps.Copy(changes, cursors)
		}
		if err := tx.Model(&current).Updates(changes).Error; err != nil {
			return err
		}
		updated = &current
		return tx.First(updated, id).Error
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// restartReceivableBillRemindersOfSite restarts the cursors of every enabled reminder of a site,
// as turning each of them off and on again would, and leaves the disabled ones alone. The
// reminders are not edited by this, so their updated time stays as it is.
func restartReceivableBillRemindersOfSite(tx *gorm.DB, siteID int, now time.Time) error {
	var reminders []*ReceivableBillReminder
	if err := lockForUpdate(tx).Where("site_id = ? AND enabled = ?", siteID, true).Order("id").Find(&reminders).Error; err != nil {
		return err
	}
	for _, reminder := range reminders {
		changes, err := restartReceivableBillReminderCursors(reminder, now)
		if err != nil {
			return err
		}
		if err := tx.Model(reminder).Updates(changes).Error; err != nil {
			return err
		}
	}
	return nil
}

// ReminderLeaseSeconds is how long claiming a reminder for sending holds it. It has to cover
// the slowest send: WeCom waits a minute before retrying a rate-limited message, up to three
// attempts per robot, and reminders sharing a robot queue behind one another. The sender
// renews the lease while it works, so a send longer than this is not claimed twice either.
const ReminderLeaseSeconds int64 = 30 * 60

// ClaimReminder claims a reminder for sending, and reports ok only when its previous lease
// had run out and this call took it.
func ClaimReminder(id int, now int64) (lease int64, ok bool, err error) {
	lease = now + ReminderLeaseSeconds
	result := DB.Model(&ReceivableBillReminder{}).Where("id = ? AND lease_until < ?", id, now).Update("lease_until", lease)
	if result.Error != nil {
		return 0, false, result.Error
	}
	return lease, result.RowsAffected == 1, nil
}

// RenewReminderLease pushes the lease held with lease further out and returns the lease to
// hold from then on. It returns 0 when the row no longer carries lease, which means another
// scan took the reminder over and this sender must stop writing to it.
func RenewReminderLease(id int, lease int64) (int64, error) {
	next := common.GetTimestamp() + ReminderLeaseSeconds
	result := DB.Model(&ReceivableBillReminder{}).Where("id = ? AND lease_until = ?", id, lease).Update("lease_until", next)
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, nil
	}
	return next, nil
}

// FinishReminder writes updates and releases the lease while the reminder still carries
// lease, and reports whether anything was written. A reminder taken over meanwhile keeps the
// new holder's state: this sender's cursors and last notice are dropped.
func FinishReminder(id int, lease int64, updates map[string]any) (bool, error) {
	values := make(map[string]any, len(updates)+2)
	maps.Copy(values, updates)
	values["lease_until"] = int64(0)
	values["updated_time"] = common.GetTimestamp()
	result := DB.Model(&ReceivableBillReminder{}).Where("id = ? AND lease_until = ?", id, lease).Updates(values)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}
