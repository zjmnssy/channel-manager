package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

var (
	// ErrSubAccountNotFound answers every operation on a user that is not a
	// live sub-account of the caller, so a provider learns nothing about other
	// users.
	ErrSubAccountNotFound = errors.New("Sub-account does not exist")
	// ErrSubAccountProviderUnavailable refuses a creation by a caller that is
	// no longer an enabled channel supplier.
	ErrSubAccountProviderUnavailable = errors.New("Unauthorized, insufficient privileges")
	// ErrSubAccountPlatformDisabled refuses a provider's enable of a
	// sub-account the platform disabled: only the platform lifts its disable.
	ErrSubAccountPlatformDisabled = errors.New("The sub-account was disabled by the platform and cannot be enabled")
)

// SubAccountListItem is a row of a provider's sub-account list.
type SubAccountListItem struct {
	Id               int    `json:"id"`
	Username         string `json:"username"`
	DisplayName      string `json:"display_name"`
	Status           int    `json:"status"`
	PlatformDisabled bool   `json:"platform_disabled"`
	ChannelsFrozenAt int64  `json:"channels_frozen_at"`
	SyncState        string `json:"sync_state"`
	ChannelCount     int64  `json:"channel_count"`
	CreatedAt        int64  `json:"created_at"`
	LastLoginAt      int64  `json:"last_login_at"`
}

// SubAccountOption names a sub-account in a provider's filters. Deleted
// sub-accounts are listed too: their channels and bills stay.
type SubAccountOption struct {
	Id          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Deleted     bool   `json:"deleted"`
}

// subAccountsOf narrows a users query to the provider's sub-accounts; an
// Unscoped query includes the deleted ones.
func subAccountsOf(query *gorm.DB, parentID int) *gorm.DB {
	return query.Where("role = ? AND parent_user_id = ?", common.RoleSupplierSubAccountUser, parentID)
}

// ListSubAccounts lists a page of the provider's live sub-accounts, newest
// first. A keyword matches part of the username or the display name.
func ListSubAccounts(parentID int, keyword string, offset, limit int) ([]SubAccountListItem, int64, error) {
	query := subAccountsOf(DB.Model(&User{}), parentID)
	if keyword != "" {
		pattern := "%" + keyword + "%"
		query = query.Where("(username LIKE ? OR display_name LIKE ?)", pattern, pattern)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var users []User
	if err := query.Omit("password", "access_token").Order("id DESC").Offset(offset).Limit(limit).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	items, err := subAccountListItems(users)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetSubAccountListItem returns the list row of a live sub-account of the
// provider, or ErrSubAccountNotFound.
func GetSubAccountListItem(parentID, id int) (*SubAccountListItem, error) {
	user, err := GetOwnedSubAccount(parentID, id)
	if err != nil {
		return nil, err
	}
	items, err := subAccountListItems([]User{*user})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

// subAccountListItems turns sub-accounts into list rows, with the channels
// each created and its synchronization state.
func subAccountListItems(users []User) ([]SubAccountListItem, error) {
	ids := make([]int, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.Id)
	}
	states, err := ChannelPushSubAccountSyncStates(ids)
	if err != nil {
		return nil, err
	}
	items := make([]SubAccountListItem, 0, len(users))
	for _, user := range users {
		var channelCount int64
		if err := CreatorChannelsScope(user.Id).Apply(DB.Model(&Channel{})).Count(&channelCount).Error; err != nil {
			return nil, err
		}
		items = append(items, SubAccountListItem{
			Id:               user.Id,
			Username:         user.Username,
			DisplayName:      user.DisplayName,
			Status:           user.Status,
			PlatformDisabled: user.PlatformDisabledAt != 0,
			ChannelsFrozenAt: user.ChannelsFrozenAt,
			SyncState:        states[user.Id],
			ChannelCount:     channelCount,
			CreatedAt:        user.CreatedAt,
			LastLoginAt:      user.LastLoginAt,
		})
	}
	return items, nil
}

// ListSubAccountOptions lists every sub-account of the provider, deleted ones
// included, oldest first.
func ListSubAccountOptions(parentID int) ([]SubAccountOption, error) {
	var users []User
	if err := subAccountsOf(DB.Unscoped().Model(&User{}), parentID).
		Select("id", "username", "display_name", "deleted_at").Order("id").Find(&users).Error; err != nil {
		return nil, err
	}
	options := make([]SubAccountOption, 0, len(users))
	for _, user := range users {
		options = append(options, SubAccountOption{Id: user.Id, Username: user.Username, DisplayName: user.DisplayName, Deleted: user.DeletedAt.Valid})
	}
	return options, nil
}

// SubAccountIDs lists the IDs of the provider's sub-accounts, oldest first;
// includeDeleted adds the deleted ones.
func SubAccountIDs(parentID int, includeDeleted bool) ([]int, error) {
	query := DB.Model(&User{})
	if includeDeleted {
		query = DB.Unscoped().Model(&User{})
	}
	var ids []int
	err := subAccountsOf(query, parentID).Order("id").Pluck("id", &ids).Error
	return ids, err
}

// CreateSubAccount creates an enabled sub-account of the provider from the
// username, display name and password of user, with no quota and the default
// group, and leaves the created row in user. The provider's row stays locked
// while it is checked to still be an enabled channel supplier and the
// sub-account is inserted. Nothing of a sign-up follows: no sign-up quota or
// its log, no inviter reward, no sidebar setup.
func CreateSubAccount(parentID int, user *User) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var parent User
		err := lockForUpdate(tx).Select("id", "role", "status").Where("id = ?", parentID).First(&parent).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSubAccountProviderUnavailable
		}
		if err != nil {
			return err
		}
		if parent.Role != common.RoleChannelSupplierUser || parent.Status != common.UserStatusEnabled {
			return ErrSubAccountProviderUnavailable
		}
		*user = User{
			Username:     user.Username,
			DisplayName:  user.DisplayName,
			Password:     user.Password,
			Role:         common.RoleSupplierSubAccountUser,
			Status:       common.UserStatusEnabled,
			ParentUserId: parentID,
		}
		if err := user.InsertWithTx(tx, 0); err != nil {
			return err
		}
		// InsertWithTx gives every new user the sign-up quota.
		user.Quota = 0
		return tx.Model(&User{}).Where("id = ?", user.Id).Update("quota", 0).Error
	})
}

// GetOwnedSubAccount reads a live sub-account of the provider without locking
// it, or returns ErrSubAccountNotFound.
func GetOwnedSubAccount(parentID, id int) (*User, error) {
	return findOwnedSubAccount(DB, parentID, id)
}

// LockOwnedSubAccount locks the row of a live sub-account of the provider
// until tx ends, or returns ErrSubAccountNotFound.
func LockOwnedSubAccount(tx *gorm.DB, parentID, id int) (*User, error) {
	return findOwnedSubAccount(lockForUpdate(tx), parentID, id)
}

func findOwnedSubAccount(query *gorm.DB, parentID, id int) (*User, error) {
	var user User
	err := subAccountsOf(query, parentID).Where("id = ?", id).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSubAccountNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// SetSubAccountChannelsFrozen freezes or unfreezes the channels of a live
// sub-account of the provider and registers their synchronization on every
// site, in one transaction that holds the sub-account's row. A sub-account
// already in that state is left as it is, and changed is false.
func SetSubAccountChannelsFrozen(parentID, id int, frozen bool, now int64) (changed bool, err error) {
	err = DB.Transaction(func(tx *gorm.DB) error {
		user, err := LockOwnedSubAccount(tx, parentID, id)
		if err != nil {
			return err
		}
		if (user.ChannelsFrozenAt != 0) == frozen {
			return nil
		}
		frozenAt := int64(0)
		if frozen {
			frozenAt = now
		}
		if err := tx.Model(&User{}).Where("id = ?", id).Update("channels_frozen_at", frozenAt).Error; err != nil {
			return err
		}
		changed = true
		return RegisterChannelPushSubAccountSyncs(tx, id, now)
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}
