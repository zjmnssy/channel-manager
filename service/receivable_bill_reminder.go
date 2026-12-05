package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"

	"github.com/bytedance/gopkg/util/gopool"
)

const (
	reminderScanInterval = time.Minute
	// reminderMaxConcurrent is how many reminders are sent at the same time.
	reminderMaxConcurrent = 4
	// reminderCycleSendHour is the Beijing hour a cycle notice waits for when its boundary is
	// today; up to reminderCycleForceHour a day still being synced is waited for as well,
	// after which the notice goes out naming the days that are missing.
	reminderCycleSendHour  = 9
	reminderCycleForceHour = 12
	// reminderIssueLogInterval is how often one reminder's broken cursor is logged. Such a
	// cursor is only put right by saving the reminder, which may be a long time coming, and a
	// line every minute until then would bury the rest of the log.
	reminderIssueLogInterval = time.Hour
)

// ReminderLeaseRenewInterval is how often the lease of a reminder being sent is pushed out.
// It is read at each use, so tests can shorten it, as with WecomRobotSendOptions.
var ReminderLeaseRenewInterval = 5 * time.Minute

// The channels a reminder goes out through, as ReminderChannelResult.Channel names them.
const (
	ReminderChannelEmail = "email"
	ReminderChannelWecom = "wecom"
	// ReminderChannelNone stands for a reminder left with nothing to send through.
	ReminderChannelNone = "none"
)

// ReminderChannelResult is how one channel of one notice ended. The results of a notice are
// stored as the reminder's last notify detail, and a test send returns them, so the console
// can show which channel failed and why.
type ReminderChannelResult struct {
	Channel string `json:"channel"`
	// RobotId is the WeCom robot of a wecom result, 0 for the other channels.
	RobotId int `json:"robot_id,omitempty"`
	// Recipients is how many addresses the email went to.
	Recipients int `json:"recipients,omitempty"`
	// Status is model.ReminderStatusSuccess or model.ReminderStatusFailed.
	Status string `json:"status"`
	// Error is why the channel failed, and is absent on success.
	Error *common.Message `json:"error,omitempty"`
}

var receivableBillReminderSchedulerOnce sync.Once

// StartReceivableBillReminderScheduler scans the bill reminders right away and then every
// minute, on the master node only. A scan runs inside the ticker loop, so the next one never
// starts before the previous one has finished.
func StartReceivableBillReminderScheduler() {
	receivableBillReminderSchedulerOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			ticker := time.NewTicker(reminderScanInterval)
			defer ticker.Stop()
			RunReceivableBillReminderScan(context.Background(), time.Now())
			for range ticker.C {
				RunReceivableBillReminderScan(context.Background(), time.Now())
			}
		})
	})
}

// RunReceivableBillReminderScan makes one scan at now and returns once every reminder it
// claimed has been sent, at most reminderMaxConcurrent of them at a time. A disabled
// reminder, and one whose site is disabled or has been deleted, is left alone.
//
// What the scan reads at its start only picks the reminders worth claiming: a reminder may
// wait minutes for a free slot, so the one it claims is judged again as it is by then.
func RunReceivableBillReminderScan(ctx context.Context, now time.Time) {
	defer func() {
		if recovered := recover(); recovered != nil {
			common.SysError(common.LogText("bill reminder scan panicked: %v", recovered))
		}
	}()

	reminders, err := model.ListReceivableBillReminders()
	if err != nil {
		common.SysError(common.LogText("bill reminder scan could not read the reminders: %v", err))
		return
	}
	options, err := model.ListReceivableBillSiteOptions()
	if err != nil {
		common.SysError(common.LogText("bill reminder scan could not read the sites: %v", err))
		return
	}
	sites := make(map[int]model.ReceivableBillSiteOption, len(options))
	for _, option := range options {
		sites[option.Id] = option
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, reminderMaxConcurrent)
	for _, reminder := range reminders {
		site, known := sites[reminder.SiteId]
		if !reminder.Enabled || !known || site.Deleted || site.Disabled {
			continue
		}
		plan, err := planReminder(reminder, now)
		if err != nil {
			common.SysError(common.LogText("bill reminder #%d could not be judged: %v", reminder.Id, err))
			continue
		}
		if plan == nil {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		gopool.Go(func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					common.SysError(common.LogText("bill reminder #%d send panicked: %v", reminder.Id, recovered))
				}
				<-slots
				wg.Done()
			}()
			deliverReminder(ctx, reminder.Id, site.Name, now)
		})
	}
	wg.Wait()
}

// reminderPlan is what one reminder needs doing at the time of a scan: the kind of notice
// that goes out, the period it covers, and the columns to write once it has been handled.
type reminderPlan struct {
	kind string
	// from and to are the period of the notice, closed-open: whole hours for an amount
	// notice, Beijing midnights for a cycle one.
	from, to time.Time
	// quota is the total an amount notice reached.
	quota int64
	// days and missing are what a cycle notice lists: the successful days with their
	// amounts, and the dates (YYYYMMDD) it could not count. Both come from one read.
	days    []ReminderDayAmount
	missing []int
	updates map[string]any
}

// planReminder decides what a reminder needs doing at now, and returns nil when nothing
// does. The cycle notice is judged first: in exclusive mode a cycle still to be handled
// pauses the amount notice, so which cycle a notice belongs to is never in doubt.
func planReminder(reminder *model.ReceivableBillReminder, now time.Time) (*reminderPlan, error) {
	exclusive := reminder.CombineMode == model.ReminderModeExclusive
	pendingCycle := false
	if reminder.CycleEnabled {
		plan, pending, err := planReminderCycle(reminder, now)
		if err != nil {
			return nil, err
		}
		if plan != nil {
			return plan, nil
		}
		pendingCycle = pending
	}
	if !reminder.AmountEnabled || (exclusive && pendingCycle) {
		return nil, nil
	}
	// Creating a reminder, enabling it and turning the amount reminder on all set this cursor,
	// so a reminder stored without one is wrong. Such a total would start in 1970, read every
	// hour the site ever had and stop at the first one missing, so no notice would ever go out
	// and nothing would say why. It waits for a save that sets the cursor again.
	if reminder.AmountFromHour == 0 {
		if reminderIssueDue(reminder.Id, reminderIssueAmountCursor) {
			common.SysError(common.LogText("bill reminder #%d has no amount start hour, its amount notice is skipped", reminder.Id))
		}
		return nil, nil
	}

	accrual, err := AccrueReminderAmount(reminder.SiteId, reminder.AmountFromHour, now)
	if err != nil {
		return nil, err
	}
	if accrual.Quota < reminder.AmountThresholdQuota {
		return nil, nil
	}
	// The total starts over from the first hour not counted, so passing the threshold several
	// times over is still one notice.
	updates := map[string]any{"amount_from_hour": accrual.CheckedEnd}
	if exclusive {
		updates["amount_sent_in_cycle"] = true
	}
	return &reminderPlan{
		kind:    model.ReminderNotifyAmount,
		from:    time.Unix(accrual.FromHour, 0).In(model.ReceivableBillLocation),
		to:      time.Unix(accrual.CheckedEnd, 0).In(model.ReceivableBillLocation),
		quota:   accrual.Quota,
		updates: updates,
	}, nil
}

// planReminderCycle decides whether the cycle notice of a reminder goes out at now, and
// reports whether a cycle is still to be handled, which pauses the amount notice in
// exclusive mode.
func planReminderCycle(reminder *model.ReceivableBillReminder, now time.Time) (*reminderPlan, bool, error) {
	days, err := reminder.CycleDayList()
	if err != nil {
		return nil, false, err
	}
	boundary, ok := model.ReminderCycleBoundaryAtOrBefore(reminder.CycleType, days, now)
	if !ok {
		return nil, false, fmt.Errorf("cycle %s has no boundary for days %v", reminder.CycleType, days)
	}
	// Turning the cycle reminder on always resets this cursor, so a reminder stored without
	// one is wrong. A notice covering [1970-01-01, boundary) would be far worse than none, so
	// the cycle is left alone until the reminder is saved again, which resets the cursor.
	//
	// Such a reminder has no cycle to wait for either, so it does not count as one still to be
	// handled: pausing the amount reminder as well would turn one broken cursor into no
	// notices at all, for as long as nobody reads the log.
	if reminder.CycleEnd == 0 {
		if reminderIssueDue(reminder.Id, reminderIssueCycleCursor) {
			common.SysError(common.LogText("bill reminder #%d has no handled cycle boundary, its cycle notice is skipped", reminder.Id))
		}
		return nil, false, nil
	}
	if boundary.Unix() <= reminder.CycleEnd {
		return nil, false, nil
	}

	from := time.Unix(reminder.CycleEnd, 0).In(model.ReceivableBillLocation)
	// A boundary earlier than today was missed while the service was down: it is handled at
	// once, without waiting for the hour or for the daily bills.
	today := boundary.Equal(receivableBeijingDay(now))
	hour := now.In(model.ReceivableBillLocation).Hour()
	if today && hour < reminderCycleSendHour {
		return nil, true, nil
	}
	ready, dayAmounts, missing, err := ReminderCycleBills(reminder.SiteId, from, boundary)
	if err != nil {
		return nil, true, err
	}
	if today && hour < reminderCycleForceHour && !ready {
		return nil, true, nil
	}

	updates := map[string]any{"cycle_end": boundary.Unix(), "amount_sent_in_cycle": false}
	kind := model.ReminderNotifyCycle
	if reminder.CombineMode == model.ReminderModeExclusive {
		// One notice per cycle: an amount notice already sent stands in for this one. The
		// amount total also starts again at the boundary, so the next cycle counts only its
		// own spending. In concurrent mode the two never touch each other's cursors.
		if reminder.AmountSentInCycle {
			kind = model.ReminderNotifyCycleSkipped
		}
		updates["amount_from_hour"] = max(reminder.AmountFromHour, boundary.Unix())
	}
	return &reminderPlan{kind: kind, from: from, to: boundary, days: dayAmounts, missing: missing, updates: updates}, true, nil
}

// The cursors whose logging reminderIssueDue throttles.
const (
	reminderIssueCycleCursor  = "cycle_cursor"
	reminderIssueAmountCursor = "amount_cursor"
)

// reminderIssues remembers when each broken cursor was last logged.
var reminderIssues = struct {
	sync.Mutex
	at map[reminderIssue]time.Time
}{at: map[reminderIssue]time.Time{}}

type reminderIssue struct {
	reminderID int
	cursor     string
}

// reminderIssueDue reports whether a reminder's broken cursor is to be logged now: at most
// once every reminderIssueLogInterval per cursor, so one row of bad data cannot fill the log.
func reminderIssueDue(reminderID int, cursor string) bool {
	issue := reminderIssue{reminderID, cursor}
	reminderIssues.Lock()
	defer reminderIssues.Unlock()
	now := time.Now()
	if last, seen := reminderIssues.at[issue]; seen && now.Sub(last) < reminderIssueLogInterval {
		return false
	}
	// Forget what has not been logged for two windows, so the reminders deleted meanwhile
	// leave nothing behind.
	for other, at := range reminderIssues.at {
		if now.Sub(at) >= 2*reminderIssueLogInterval {
			delete(reminderIssues.at, other)
		}
	}
	reminderIssues.at[issue] = now
	return true
}

// ForgetReminderIssueLogs forgets which broken cursors have been logged, so the next one is
// reported at once instead of waiting the window out. The throttle is process-wide and keyed
// by reminder id, so a test that asserts on those lines starts by clearing it; otherwise a
// second run in the same process would find the line of that id already spent.
func ForgetReminderIssueLogs() {
	reminderIssues.Lock()
	defer reminderIssues.Unlock()
	clear(reminderIssues.at)
}

// deliverReminder claims the reminder, judges it again from the row as it is now, carries out
// what that calls for, and writes the new cursors and last notice in one go, releasing the
// claim. A reminder another scan already claimed is left to it; so is one whose claim was
// taken over while this send ran, whose result is dropped.
//
// The scan picked the reminder from the row it read at its start, and the reminder may have
// waited minutes for a free slot since, long enough to be disabled, edited or deleted. One no
// longer due is let go unsent, as ClaimDueReceivableRow lets go a bill no longer due.
//
// Whatever the channels answered, the notice counts as handled and the cursors move on: a
// failed notice is shown as the last notice and never sent again.
func deliverReminder(ctx context.Context, id int, siteName string, now time.Time) {
	lease, claimed, err := model.ClaimReminder(id, now.Unix())
	if err != nil {
		common.SysError(common.LogText("bill reminder #%d could not be claimed: %v", id, err))
		return
	}
	if !claimed {
		return
	}
	held := &reminderLease{id: id, until: lease}
	stop, renewing := make(chan struct{}), make(chan struct{})
	gopool.Go(func() {
		defer close(renewing)
		held.renewUntil(ctx, stop)
	})
	// Waiting for the renewing to end holds the lease still while it is used to finish the
	// send. It runs on the way out of a panic too: a lease renewed for ever would make the
	// reminder impossible to claim again, the one failure here that could not right itself.
	stopRenewing := sync.OnceFunc(func() {
		close(stop)
		<-renewing
	})
	defer stopRenewing()

	reminder, err := model.GetReceivableBillReminder(id)
	if errors.Is(err, model.ErrReceivableBillReminderNotFound) {
		// Deleted meanwhile, its lease with it.
		return
	}
	var plan *reminderPlan
	if err == nil && reminder.Enabled {
		plan, err = planReminder(reminder, now)
	}
	// Writing no column only releases the claim: the reminder stays as it is, and a later scan
	// judges it again.
	updates := map[string]any{}
	switch {
	case err != nil:
		common.SysError(common.LogText("bill reminder #%d could not be judged again once claimed: %v", id, err))
	case plan != nil:
		updates, err = notifyReminder(reminder, siteName, plan, now)
		if err != nil {
			// Nothing is written, the cursors included, so the next scan judges this again.
			common.SysError(common.LogText("bill reminder #%d could not be sent: %v", id, err))
			updates = map[string]any{}
		}
	}
	stopRenewing()
	written, err := model.FinishReminder(id, held.current(), updates)
	if err != nil {
		common.SysError(common.LogText("bill reminder #%d result could not be saved: %v", id, err))
		return
	}
	if !written {
		common.SysError(common.LogText("bill reminder #%d was taken over while it was being sent, its result was dropped", id))
	}
}

// notifyReminder sends the notice plan calls for and returns the columns to write for it. A
// cycle notice an amount notice stood in for sends nothing and only moves the cursors on.
func notifyReminder(reminder *model.ReceivableBillReminder, siteName string, plan *reminderPlan, now time.Time) (map[string]any, error) {
	updates := plan.updates
	updates["last_notified_at"] = now.Unix()
	updates["last_notify_kind"] = plan.kind
	updates["last_notify_status"] = model.ReminderStatusSkipped
	updates["last_notify_detail"] = ""
	if plan.kind == model.ReminderNotifyCycleSkipped {
		return updates, nil
	}

	emails, robotIDs, err := reminderChannels(reminder)
	if err != nil {
		return nil, err
	}
	results := sendReminderMessage(emails, robotIDs, buildReminderMessage(reminder, siteName, plan))
	updates["last_notify_status"] = reminderNotifyStatus(results)
	// The notice has gone out by now, so a detail that cannot be stored must not undo the
	// cursors and have the whole notice sent again.
	detail, err := common.Marshal(results)
	if err != nil {
		common.SysError(common.LogText("bill reminder #%d notify detail could not be stored: %v", reminder.Id, err))
		return updates, nil
	}
	updates["last_notify_detail"] = string(detail)
	return updates, nil
}

// buildReminderMessage writes the notice plan calls for, in Simplified Chinese. A cycle notice
// lists the days of the plan, which were read with its missing dates in one go.
func buildReminderMessage(reminder *model.ReceivableBillReminder, siteName string, plan *reminderPlan) ReminderMessage {
	if plan.kind == model.ReminderNotifyAmount {
		// The threshold is stored in the receivable bill's own quota unit, so the total is
		// read in it too and the two amounts are comparable.
		return BuildAmountReminderMessage(siteName, plan.from, plan.to, plan.quota,
			reminder.AmountThresholdQuota, model.ReceivableBillQuotaPerUnit)
	}
	return BuildCycleReminderMessage(siteName, plan.from, plan.to, plan.days, plan.missing)
}

// reminderChannels reads the channels a reminder sends through.
func reminderChannels(reminder *model.ReceivableBillReminder) (emails []string, robotIDs []int, err error) {
	if emails, err = reminder.EmailList(); err != nil {
		return nil, nil, err
	}
	robotIDs, err = reminder.WecomRobotIdList()
	return emails, robotIDs, err
}

// SendReminderTest sends one sample notice through every channel of the reminder and returns
// how each of them ended. It changes nothing about the reminder: no cursor moves, and the
// last notice stays as it is.
func SendReminderTest(reminder *model.ReceivableBillReminder) []ReminderChannelResult {
	emails, robotIDs, err := reminderChannels(reminder)
	if err != nil {
		common.SysError(common.LogText("bill reminder #%d channels could not be read: %v", reminder.Id, err))
		return []ReminderChannelResult{reminderNoChannelResult()}
	}
	name := SanitizeReminderText(reminder.Name)
	subject := i18n.Translate(reminderLang, i18n.MsgReceivableBillReminderTestSubject, map[string]any{"Name": name})
	body := i18n.Translate(reminderLang, i18n.MsgReceivableBillReminderTestContent,
		map[string]any{"System": common.SystemName, "Name": name})
	return sendReminderMessage(emails, robotIDs, ReminderMessage{
		Subject:  subject,
		HTML:     "<h3>" + html.EscapeString(subject) + "</h3>\n<p>" + html.EscapeString(body) + "</p>\n",
		Markdown: "**" + subject + "**\n" + body,
	})
}

// sendReminderMessage sends message through every channel at once, the email one way and
// each robot another, and returns one result per channel: the email first, then the robots in
// the order they are configured. Robots each have their own pacing, so they do not hold one
// another up; two reminders sharing a robot are paced one after the other as always.
func sendReminderMessage(emails []string, robotIDs []int, message ReminderMessage) []ReminderChannelResult {
	if len(emails) == 0 && len(robotIDs) == 0 {
		return []ReminderChannelResult{reminderNoChannelResult()}
	}
	results := make([]ReminderChannelResult, 0, 1+len(robotIDs))
	if len(emails) > 0 {
		results = append(results, ReminderChannelResult{Channel: ReminderChannelEmail, Recipients: len(emails)})
	}
	for _, id := range robotIDs {
		results = append(results, ReminderChannelResult{Channel: ReminderChannelWecom, RobotId: id})
	}

	var wg sync.WaitGroup
	for i := range results {
		result := &results[i]
		wg.Go(func() {
			recordReminderChannel(result, func() *common.Message {
				if result.Channel == ReminderChannelEmail {
					return SendReminderEmail(emails, message.Subject, message.HTML)
				}
				return sendReminderToWecomRobot(result.RobotId, message)
			})
		})
	}
	wg.Wait()
	return results
}

// reminderNoChannelResult is the result of a reminder with no channel left: every robot
// deleted, every address removed. Nothing can be sent, and the console shows why.
func reminderNoChannelResult() ReminderChannelResult {
	return ReminderChannelResult{Channel: ReminderChannelNone, Status: model.ReminderStatusFailed,
		Error: common.NewMessage("No notification channel is available")}
}

// recordReminderChannel runs one channel's send and stores how it ended. A panic becomes a
// failed channel: these run in goroutines of their own, where a panic would otherwise take
// the whole process down.
func recordReminderChannel(result *ReminderChannelResult, send func() *common.Message) {
	defer func() {
		if recovered := recover(); recovered != nil {
			common.SysError(common.LogText("bill reminder channel send panicked: %v", recovered))
			result.Status = model.ReminderStatusFailed
			result.Error = common.NewMessage("Internal error: {{detail}}", map[string]any{"detail": fmt.Sprint(recovered)})
		}
	}()
	failure := send()
	result.Status = model.ReminderStatusSuccess
	if failure != nil {
		result.Status, result.Error = model.ReminderStatusFailed, failure
	}
}

// sendReminderToWecomRobot reads the robot and sends the notice to it. A robot that is gone,
// or that cannot be read, is a failed channel: the notice did not reach that group chat.
func sendReminderToWecomRobot(robotID int, message ReminderMessage) *common.Message {
	robot, err := model.GetWecomRobot(robotID)
	if err != nil {
		if !errors.Is(err, model.ErrWecomRobotNotFound) {
			common.SysError(common.LogText("bill reminder could not read WeCom robot #%d: %v", robotID, err))
		}
		return common.NewMessage("Robot does not exist")
	}
	return SendWecomRobotMessageSync(robot, WecomMessage{Type: WecomMessageMarkdown, Content: message.Markdown})
}

// reminderNotifyStatus sums up the channel results of one notice.
func reminderNotifyStatus(results []ReminderChannelResult) string {
	failed := 0
	for _, result := range results {
		if result.Status == model.ReminderStatusFailed {
			failed++
		}
	}
	switch failed {
	case 0:
		return model.ReminderStatusSuccess
	case len(results):
		return model.ReminderStatusFailed
	default:
		return model.ReminderStatusPartial
	}
}

// reminderLease keeps the lease of a reminder being sent current, so a send slower than the
// lease is not claimed again by the next scan. The lease to finish the send with changes
// every time it is renewed.
type reminderLease struct {
	mutex sync.Mutex
	id    int
	until int64
	lost  bool
}

// renewUntil renews the lease every ReminderLeaseRenewInterval, until stop is closed or ctx
// is done.
func (l *reminderLease) renewUntil(ctx context.Context, stop <-chan struct{}) {
	ticker := time.NewTicker(ReminderLeaseRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.renew()
		case <-stop:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (l *reminderLease) renew() {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.lost {
		return
	}
	next, err := model.RenewReminderLease(l.id, l.until)
	if err != nil {
		common.SysError(common.LogText("bill reminder #%d lease could not be renewed: %v", l.id, err))
		return
	}
	if next == 0 {
		// Another scan holds the reminder now; finishing with this lease writes nothing.
		l.lost = true
		common.SysError(common.LogText("bill reminder #%d lease was taken over while it was being sent", l.id))
		return
	}
	l.until = next
}

// current is the lease the reminder carries now, to finish the send with.
func (l *reminderLease) current() int64 {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.until
}
