package model

import (
	"slices"

	"github.com/QuantumNous/new-api/common"

	"github.com/samber/lo"
	"gorm.io/gorm"
)

// ChannelScope is the set of channels a query may read. Every caller names its
// scope: AllChannelsScope for administrators and system tasks,
// CreatorChannelsScope for the channels a channel supplier manages, and
// SupplierReadChannelsScope for the channels a channel supplier lists. The
// zero value matches no channel, so a missing scope never widens to every
// channel.
type ChannelScope struct {
	all           bool
	creatorUserID int
	// A read scope, which a privateCreatorUserID marks, covers the supplier
	// channels of creatorUserIDs. Of those, only the channels of
	// privateCreatorUserID are the requester's own, the only ones a search
	// matches by key or address.
	creatorUserIDs       []int
	privateCreatorUserID int
}

// AllChannelsScope covers every channel, for administrators and system tasks.
func AllChannelsScope() ChannelScope {
	return ChannelScope{all: true}
}

// CreatorChannelsScope covers the channels the user created as a channel
// supplier. A user who created channels as an administrator and later became a
// supplier cannot reach those channels, which take part in relaying. A user ID
// of zero or less matches no channel.
func CreatorChannelsScope(userID int) ChannelScope {
	return ChannelScope{creatorUserID: userID}
}

// SupplierReadChannelsScope covers the supplier channels of the users in
// creatorUserIDs, for ownerUserID to list: a channel supplier lists its own
// channels and those of its sub-accounts. A search in the scope matches keys
// and addresses on the owner's channels alone, so the owner cannot probe the
// secrets of the others. An empty list, or an owner ID of zero or less,
// matches no channel.
func SupplierReadChannelsScope(ownerUserID int, creatorUserIDs []int) ChannelScope {
	if ownerUserID <= 0 {
		return ChannelScope{}
	}
	return ChannelScope{creatorUserIDs: creatorUserIDs, privateCreatorUserID: ownerUserID}
}

// IsAll reports whether the scope covers every channel.
func (s ChannelScope) IsAll() bool {
	return s.all
}

// Apply limits a query whose only table is channels to the scope. Use it only
// on a query without a chained Or: GORM joins a later Where to the last Or
// branch, as in "a OR b AND scope", so the scope would bind that branch alone.
func (s ChannelScope) Apply(query *gorm.DB) *gorm.DB {
	if s.all {
		return query
	}
	if s.privateCreatorUserID > 0 {
		if len(s.creatorUserIDs) == 0 {
			return query.Where("1 = 0")
		}
		return query.Where("creator_user_id IN ? AND creator_role = ?", s.creatorUserIDs, common.RoleChannelSupplierUser)
	}
	if s.creatorUserID <= 0 {
		return query.Where("1 = 0")
	}
	return query.Where("creator_user_id = ? AND creator_role = ?", s.creatorUserID, common.RoleChannelSupplierUser)
}

// searchCondition is the condition of a channel search for keyword among the
// channels with a model like model: the keyword matches the ID, a part of the
// name, the whole key or a part of the address of a channel. In a read scope
// the key and the address are matched on the requester's own channels alone.
func (s ChannelScope) searchCondition(keyword, model string) (string, []any) {
	modelsCol, baseURLCol := "`models`", "`base_url`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		modelsCol, baseURLCol = `"models"`, `"base_url"`
	}
	id, pattern, modelPattern := common.String2Int(keyword), "%"+keyword+"%", "%"+model+"%"
	if s.privateCreatorUserID > 0 {
		return "(id = ? OR name LIKE ? OR (creator_user_id = ? AND (" + commonKeyCol + " = ? OR " + baseURLCol + " LIKE ?))) AND " + modelsCol + " LIKE ?",
			[]any{id, pattern, s.privateCreatorUserID, keyword, pattern, modelPattern}
	}
	return "(id = ? OR name LIKE ? OR " + commonKeyCol + " = ? OR " + baseURLCol + " LIKE ?) AND " + modelsCol + " LIKE ?",
		[]any{id, pattern, keyword, pattern, modelPattern}
}

// applyByChannelID limits a query on a table that refers to channels by
// channel_id, such as abilities, to the channels in the scope. The query of
// AllChannelsScope is left as it is. Like Apply, it is only for a query
// without a chained Or.
func (s ChannelScope) applyByChannelID(query *gorm.DB) *gorm.DB {
	if s.all {
		return query
	}
	return query.Where("channel_id IN (?)", s.ChannelIDQuery())
}

// ChannelIDQuery selects the IDs of the channels in the scope, for filtering
// tables that reference channels by channel_id.
func (s ChannelScope) ChannelIDQuery() *gorm.DB {
	return s.Apply(DB.Model(&Channel{}).Select("id"))
}

// ChannelIDsWithinScope reports whether every ID names an existing channel in
// the scope. A repeated ID counts once, and an empty list names no channel.
func ChannelIDsWithinScope(scope ChannelScope, ids []int) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	uniqueIDs := lo.Uniq(ids)
	var count int64
	if err := scope.Apply(DB.Model(&Channel{}).Where("id IN ?", uniqueIDs)).Count(&count).Error; err != nil {
		return false, err
	}
	return count == int64(len(uniqueIDs)), nil
}

// GetEnabledModelsInScope lists the distinct models enabled on the channels in
// the scope.
func GetEnabledModelsInScope(scope ChannelScope) []string {
	var models []string
	DB.Table("abilities").
		Where("enabled = ? AND channel_id IN (?)", true, scope.ChannelIDQuery()).
		Distinct("model").
		Pluck("model", &models)
	return models
}

// FillChannelCreatorNames sets the creator username of each channel. A
// channel without a creator, or whose creator was deleted, gets an empty name.
// A channel whose creator is a provider sub-account, deleted or not, also gets
// the ID and username of the sub-account's provider, deleted or not.
func FillChannelCreatorNames(channels []*Channel) error {
	creatorIDs := channelCreatorIDs(channels)
	usernames := make(map[int]string)
	providerIDs := make(map[int]int)
	if len(creatorIDs) > 0 {
		var creators []User
		if err := DB.Unscoped().Select("id", "username", "role", "parent_user_id", "deleted_at").Where("id IN ?", creatorIDs).Find(&creators).Error; err != nil {
			return err
		}
		for _, creator := range creators {
			if !creator.DeletedAt.Valid {
				usernames[creator.Id] = creator.Username
			}
			if creator.Role == common.RoleSupplierSubAccountUser && creator.ParentUserId > 0 {
				providerIDs[creator.Id] = creator.ParentUserId
			}
		}
	}
	providerUsernames := make(map[int]string)
	if len(providerIDs) > 0 {
		var providers []User
		if err := DB.Unscoped().Select("id", "username").Where("id IN ?", lo.Uniq(lo.Values(providerIDs))).Find(&providers).Error; err != nil {
			return err
		}
		for _, provider := range providers {
			providerUsernames[provider.Id] = provider.Username
		}
	}
	for _, channel := range channels {
		channel.CreatorUsername = usernames[channel.CreatorUserId]
		channel.CreatorParentUserId = providerIDs[channel.CreatorUserId]
		channel.CreatorParentUsername = providerUsernames[channel.CreatorParentUserId]
	}
	return nil
}

// FillChannelSubAccountFrozen marks each channel created by a provider
// sub-account, deleted or not, whose channels are frozen.
func FillChannelSubAccountFrozen(channels []*Channel) error {
	creatorIDs := channelCreatorIDs(channels)
	if len(creatorIDs) == 0 {
		return nil
	}
	var frozenIDs []int
	if err := DB.Unscoped().Model(&User{}).
		Where("id IN ? AND role = ? AND channels_frozen_at > 0", creatorIDs, common.RoleSupplierSubAccountUser).
		Pluck("id", &frozenIDs).Error; err != nil {
		return err
	}
	for _, channel := range channels {
		channel.SubAccountFrozen = slices.Contains(frozenIDs, channel.CreatorUserId)
	}
	return nil
}

// channelCreatorIDs lists the distinct creators of the channels.
func channelCreatorIDs(channels []*Channel) []int {
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel.CreatorUserId > 0 {
			ids = append(ids, channel.CreatorUserId)
		}
	}
	return lo.Uniq(ids)
}

// ReadOnlyChannelView is a listed channel for a requester who may only see
// it, as a provider sees a channel of one of its sub-accounts: the fields the
// channel list shows, and none of those that can hold a credential or an
// upstream setting, such as the address, the overrides and the settings.
func ReadOnlyChannelView(channel *Channel) *Channel {
	return &Channel{
		Id:                 channel.Id,
		Type:               channel.Type,
		Status:             channel.Status,
		Name:               channel.Name,
		Weight:             channel.Weight,
		Priority:           channel.Priority,
		CreatedTime:        channel.CreatedTime,
		TestTime:           channel.TestTime,
		ResponseTime:       channel.ResponseTime,
		Balance:            channel.Balance,
		BalanceUpdatedTime: channel.BalanceUpdatedTime,
		Models:             channel.Models,
		Group:              channel.Group,
		UsedQuota:          channel.UsedQuota,
		Tag:                channel.Tag,
		Remark:             channel.Remark,
		AutoBan:            channel.AutoBan,
		ChannelInfo: ChannelInfo{
			IsMultiKey:   channel.ChannelInfo.IsMultiKey,
			MultiKeySize: channel.ChannelInfo.MultiKeySize,
			MultiKeyMode: channel.ChannelInfo.MultiKeyMode,
		},
		CreatorUserId:    channel.CreatorUserId,
		CreatorRole:      channel.CreatorRole,
		CreatorUsername:  channel.CreatorUsername,
		SubAccountFrozen: channel.SubAccountFrozen,
		ReadOnly:         true,
	}
}
