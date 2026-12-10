package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The synchronization state of a provider sub-account, as its provider's list
// shows it.
const (
	ChannelPushSubAccountSyncSynced  = "synced"
	ChannelPushSubAccountSyncSyncing = "syncing"
	ChannelPushSubAccountSyncFailed  = "failed"
)

// ChannelPushSubAccountSync is the synchronization a site owes a provider
// sub-account after its provider froze or unfroze its channels: at most one
// row per sub-account and site. Whoever runs it reads the freeze state at that
// moment, so repeated freezes and unfreezes share the row.
type ChannelPushSubAccountSync struct {
	Id               int `json:"id"`
	SubAccountUserId int `json:"sub_account_user_id" gorm:"not null;uniqueIndex:uk_channel_push_sub_account_site,priority:1"`
	SiteId           int `json:"site_id" gorm:"not null;uniqueIndex:uk_channel_push_sub_account_site,priority:2"`
	// NextAttemptAt is when the synchronization is due; 0 means none is pending.
	NextAttemptAt int64 `json:"next_attempt_at" gorm:"not null;default:0;index"`
	// Attempts counts the failed runs since the last registration and sets the
	// backoff of the next one.
	Attempts  int   `json:"attempts" gorm:"not null;default:0"`
	LastRunId int   `json:"last_run_id" gorm:"not null;default:0"`
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
}

// RegisterChannelPushSubAccountSyncs makes every site that is not deleted owe
// the sub-account a synchronization due now, whether the site is disabled or
// signed in as a common user, and whether or not the provider is still in one
// of its push tasks: channels pushed earlier may still be on it. A registration
// already there starts over and keeps its last run. Call it in the transaction
// that changes the sub-account's freeze state.
func RegisterChannelPushSubAccountSyncs(tx *gorm.DB, subAccountID int, now int64) error {
	var siteIDs []int
	if err := tx.Model(&ThirdPartySite{}).Order("id").Pluck("id", &siteIDs).Error; err != nil {
		return err
	}
	if len(siteIDs) == 0 {
		return nil
	}
	rows := make([]ChannelPushSubAccountSync, 0, len(siteIDs))
	for _, siteID := range siteIDs {
		rows = append(rows, ChannelPushSubAccountSync{SubAccountUserId: subAccountID, SiteId: siteID, NextAttemptAt: now, CreatedAt: now, UpdatedAt: now})
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "sub_account_user_id"}, {Name: "site_id"}},
		DoUpdates: clause.Assignments(map[string]any{"next_attempt_at": now, "attempts": 0, "updated_at": now}),
	}).Create(&rows).Error
}

// ChannelPushSubAccountSyncStates returns the synchronization state of each
// sub-account, from its registrations on usable sites only: not deleted, not
// disabled and signed in as an administrator, since the others are not run.
// A registration retrying after a failure, or settled with a failed or partial
// last run, makes it failed; otherwise one still due, or whose last run is
// still running, makes it syncing; otherwise, with no registration too, it is
// synced.
func ChannelPushSubAccountSyncStates(subAccountIDs []int) (map[int]string, error) {
	states := make(map[int]string, len(subAccountIDs))
	for _, id := range subAccountIDs {
		states[id] = ChannelPushSubAccountSyncSynced
	}
	if len(subAccountIDs) == 0 {
		return states, nil
	}
	var rows []struct {
		SubAccountUserId int
		NextAttemptAt    int64
		Attempts         int
		RunStatus        string
	}
	err := DB.Table("channel_push_sub_account_syncs AS s").
		Select("s.sub_account_user_id, s.next_attempt_at, s.attempts, COALESCE(r.status, '') AS run_status").
		Joins("JOIN third_party_sites AS t ON t.id = s.site_id AND t.deleted_at IS NULL AND t.disabled_at = ? AND t.remote_user_role <> ?", 0, ThirdPartySiteRoleCommon).
		Joins("LEFT JOIN channel_push_runs AS r ON r.id = s.last_run_id").
		Where("s.sub_account_user_id IN ?", subAccountIDs).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id := row.SubAccountUserId
		retrying := row.NextAttemptAt > 0 && row.Attempts > 0
		lastRunFailed := row.NextAttemptAt == 0 && (row.RunStatus == ChannelPushRunFailed || row.RunStatus == ChannelPushRunPartial)
		if retrying || lastRunFailed {
			states[id] = ChannelPushSubAccountSyncFailed
			continue
		}
		if states[id] != ChannelPushSubAccountSyncFailed && (row.NextAttemptAt > 0 || row.RunStatus == ChannelPushRunRunning) {
			states[id] = ChannelPushSubAccountSyncSyncing
		}
	}
	return states, nil
}

// ListDueChannelPushSubAccountSyncs deletes the registrations of deleted sites,
// then returns the ones due now on usable sites, earliest first. A site that is
// disabled, or signed in as a common user, keeps its registration until it is
// usable again.
func ListDueChannelPushSubAccountSyncs(now int64, limit int) ([]ChannelPushSubAccountSync, error) {
	if err := DB.Where("site_id IN (?)", DB.Unscoped().Model(&ThirdPartySite{}).Select("id").
		Where("deleted_at IS NOT NULL")).Delete(&ChannelPushSubAccountSync{}).Error; err != nil {
		return nil, err
	}
	var syncs []ChannelPushSubAccountSync
	err := DB.Where("next_attempt_at > ? AND next_attempt_at <= ? AND site_id IN (?)", 0, now,
		DB.Model(&ThirdPartySite{}).Select("id").Where("disabled_at = ? AND remote_user_role <> ?", 0, ThirdPartySiteRoleCommon)).
		Order("next_attempt_at asc").Order("id asc").Limit(limit).Find(&syncs).Error
	return syncs, err
}

// ClaimChannelPushSubAccountSync takes the registration off the queue, inserts
// the run that performs it, and points the registration at that run, in one
// transaction. The queue is cleared only while next_attempt_at still holds the
// value read by the scan; ok is false when someone else changed it. The run
// type follows the sub-account's freeze state at this moment.
func ClaimChannelPushSubAccountSync(sync ChannelPushSubAccountSync, now int64) (run *ChannelPushRun, ok bool, err error) {
	if sync.NextAttemptAt <= 0 {
		return nil, false, nil
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ChannelPushSubAccountSync{}).
			Where("id = ? AND next_attempt_at = ?", sync.Id, sync.NextAttemptAt).
			Update("next_attempt_at", 0)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		var subAccounts []User
		if err := tx.Unscoped().Select("id", "username", "parent_user_id", "channels_frozen_at").
			Where("id = ?", sync.SubAccountUserId).Limit(1).Find(&subAccounts).Error; err != nil {
			return err
		}
		subAccount := User{}
		if len(subAccounts) > 0 {
			subAccount = subAccounts[0]
		}
		runType := ChannelPushRunTypeSubAccountUnfreeze
		if subAccount.ChannelsFrozenAt > 0 {
			runType = ChannelPushRunTypeSubAccountFreeze
		}
		var sites []ThirdPartySite
		if err := tx.Unscoped().Select("id", "name").Where("id = ?", sync.SiteId).Limit(1).Find(&sites).Error; err != nil {
			return err
		}
		siteName := ""
		if len(sites) > 0 {
			siteName = sites[0].Name
		}
		refs := []ChannelPushSupplierRef{}
		if subAccount.ParentUserId > 0 {
			var parents []User
			if err := tx.Unscoped().Select("id", "username").Where("id = ?", subAccount.ParentUserId).
				Limit(1).Find(&parents).Error; err != nil {
				return err
			}
			parentUsername := ""
			if len(parents) > 0 {
				parentUsername = parents[0].Username
			}
			refs = append(refs, ChannelPushSupplierRef{Id: subAccount.ParentUserId, Username: parentUsername})
		}
		encoded, err := common.Marshal(refs)
		if err != nil {
			return err
		}
		run = &ChannelPushRun{
			TaskId:             0,
			SiteId:             sync.SiteId,
			SiteName:           siteName,
			RunType:            runType,
			SubAccountUserId:   sync.SubAccountUserId,
			SubAccountUsername: subAccount.Username,
			Suppliers:          string(encoded),
			Status:             ChannelPushRunRunning,
			StartedAt:          now,
		}
		if err := tx.Create(run).Error; err != nil {
			return err
		}
		if subAccount.ParentUserId > 0 {
			if err := tx.Create(&ChannelPushRunSupplier{RunId: run.Id, SupplierUserId: subAccount.ParentUserId}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&ChannelPushSubAccountSync{}).Where("id = ?", sync.Id).Update("last_run_id", run.Id).Error; err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return nil, false, err
	}
	return run, true, nil
}

// SettleChannelPushSubAccountSync records the outcome of a synchronization run
// on the registration it was claimed for, if that registration still points at
// the run and is still claimed. A success clears the failure count; a failed or
// partial run counts one more failure and queues the registration after the
// backoff retryDelay returns for that count.
func SettleChannelPushSubAccountSync(run *ChannelPushRun, now int64, retryDelay func(attempts int) time.Duration) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var syncs []ChannelPushSubAccountSync
		if err := tx.Where("last_run_id = ? AND next_attempt_at = ?", run.Id, 0).Limit(1).Find(&syncs).Error; err != nil {
			return err
		}
		if len(syncs) == 0 {
			return nil
		}
		updates := map[string]any{"updated_at": now}
		switch run.Status {
		case ChannelPushRunSuccess:
			updates["attempts"] = 0
		case ChannelPushRunFailed, ChannelPushRunPartial:
			attempts := syncs[0].Attempts + 1
			updates["attempts"] = attempts
			updates["next_attempt_at"] = now + int64(retryDelay(attempts)/time.Second)
		default:
			return nil
		}
		return tx.Model(&ChannelPushSubAccountSync{}).
			Where("id = ? AND last_run_id = ? AND next_attempt_at = ?", syncs[0].Id, run.Id, 0).
			Updates(updates).Error
	})
}

// GetChannelPushSubAccount reads a sub-account as stored, deleted or not, with
// the fields its synchronization run needs, or returns ErrSubAccountNotFound.
func GetChannelPushSubAccount(id int) (*User, error) {
	var users []User
	if err := DB.Unscoped().Select("id", "username", "role", "parent_user_id", "channels_frozen_at", "deleted_at").
		Where("id = ?", id).Limit(1).Find(&users).Error; err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, ErrSubAccountNotFound
	}
	return &users[0], nil
}
