package controller

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// isChannelSupplierRequester reports whether the caller is a channel supplier
// or one of its provider sub-accounts. Both manage their own channels under
// the same supplier rules.
func isChannelSupplierRequester(c *gin.Context) bool {
	role := c.GetInt("role")
	return role == common.RoleChannelSupplierUser || role == common.RoleSupplierSubAccountUser
}

// channelScopeFromContext returns the channels the authenticated user may
// reach, from the user ID and role the auth middleware set: every channel for
// an administrator, the user's own channels for a channel supplier or one of
// its sub-accounts, and none for anyone else.
func channelScopeFromContext(c *gin.Context) model.ChannelScope {
	role := c.GetInt("role")
	if role >= common.RoleAdminUser {
		return model.AllChannelsScope()
	}
	if isChannelSupplierRequester(c) {
		return model.CreatorChannelsScope(c.GetInt("id"))
	}
	return model.CreatorChannelsScope(0)
}

// channelReadScopeFromContext returns the channels the authenticated user may
// list: a channel supplier lists its own channels and those of its
// sub-accounts, deleted ones included, and anyone else the channels of
// channelScopeFromContext. A channel supplier alone may send
// creator_user_ids, a comma-separated list of itself and its sub-accounts, to
// list the channels of those users only. On a creator_user_ids anyone else
// sends, or one naming another user, it answers "Invalid parameters" and
// returns false.
func channelReadScopeFromContext(c *gin.Context) (model.ChannelScope, bool) {
	creatorIDs, ok := parseReceivableIDList(c.Query("creator_user_ids"), 1)
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return model.ChannelScope{}, false
	}
	if c.GetInt("role") != common.RoleChannelSupplierUser {
		if creatorIDs != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return model.ChannelScope{}, false
		}
		return channelScopeFromContext(c), true
	}
	supplierID := c.GetInt("id")
	subAccountIDs, err := model.SubAccountIDs(supplierID, true)
	if err != nil {
		common.ApiError(c, err)
		return model.ChannelScope{}, false
	}
	readableIDs := append([]int{supplierID}, subAccountIDs...)
	if creatorIDs == nil {
		return model.SupplierReadChannelsScope(supplierID, readableIDs), true
	}
	for _, id := range creatorIDs {
		if !slices.Contains(readableIDs, id) {
			common.ApiErrorT(c, "Invalid parameters")
			return model.ChannelScope{}, false
		}
	}
	return model.SupplierReadChannelsScope(supplierID, creatorIDs), true
}

// rejectChannelOutsideScope answers "Channel does not exist" and returns true
// when the channel is not in the user's scope, whether it belongs to someone
// else or does not exist at all, so a channel supplier cannot tell the two
// apart; only a channel of the supplier's own sub-accounts, which it lists, is
// answered as read-only. An administrator is never rejected and costs no
// query. Call it as soon as the channel ID is parsed, before any lock, read,
// check or outbound request on that channel.
func rejectChannelOutsideScope(c *gin.Context, channelID int) bool {
	return rejectChannelIDsOutsideScope(c, []int{channelID}, "Channel does not exist")
}

// rejectChannelsOutsideScope answers "One or more channels do not exist" and
// returns true when any channel of a batch request is not in the user's
// scope, so the whole batch is refused and a missing ID looks the same as
// someone else's. An administrator is never rejected and costs no query.
func rejectChannelsOutsideScope(c *gin.Context, channelIDs []int) bool {
	return rejectChannelIDsOutsideScope(c, channelIDs, "One or more channels do not exist")
}

// rejectChannelIDsOutsideScope answers missingMessage and returns true when
// any of the channels is not in the user's scope. A channel supplier that
// names a channel of one of its sub-accounts, which it lists but cannot act
// on, is told "Sub-account channels are read-only" instead; any other channel
// it cannot reach still looks missing.
func rejectChannelIDsOutsideScope(c *gin.Context, channelIDs []int, missingMessage string) bool {
	scope := channelScopeFromContext(c)
	if scope.IsAll() {
		return false
	}
	within, err := model.ChannelIDsWithinScope(scope, channelIDs)
	if err != nil {
		common.ApiError(c, err)
		return true
	}
	if within {
		return false
	}
	if c.GetInt("role") == common.RoleChannelSupplierUser {
		supplierID := c.GetInt("id")
		subAccountIDs, err := model.SubAccountIDs(supplierID, true)
		if err != nil {
			common.ApiError(c, err)
			return true
		}
		var readOnlyCount int64
		query := model.DB.Model(&model.Channel{}).Where("id IN ?", channelIDs)
		if err := model.SupplierReadChannelsScope(supplierID, subAccountIDs).Apply(query).Count(&readOnlyCount).Error; err != nil {
			common.ApiError(c, err)
			return true
		}
		if readOnlyCount > 0 {
			common.ApiErrorT(c, "Sub-account channels are read-only")
			return true
		}
	}
	common.ApiErrorT(c, missingMessage)
	return true
}

// presentChannelsForRequester prepares listed channels for the requester.
// Every requester sees which channels belong to a sub-account whose channels
// are frozen. An administrator also sees each channel's creator and, for a
// sub-account, the sub-account's provider. A channel supplier sees each
// channel's creator too, and gets each channel of its sub-accounts as a
// read-only row without anything that can hold a credential or an upstream
// setting.
func presentChannelsForRequester(c *gin.Context, channels []*model.Channel) ([]*model.Channel, error) {
	if err := model.FillChannelSubAccountFrozen(channels); err != nil {
		return nil, err
	}
	role := c.GetInt("role")
	if role < common.RoleAdminUser && role != common.RoleChannelSupplierUser {
		return channels, nil
	}
	if err := model.FillChannelCreatorNames(channels); err != nil {
		return nil, err
	}
	if role != common.RoleChannelSupplierUser {
		return channels, nil
	}
	supplierID := c.GetInt("id")
	for i, channel := range channels {
		if channel.CreatorUserId != supplierID {
			channels[i] = model.ReadOnlyChannelView(channel)
		}
	}
	return channels, nil
}

// buildChannelListQuery selects the channels in scope that match the list
// filters; a negative typeFilter matches every type.
func buildChannelListQuery(scope model.ChannelScope, group string, statusFilter int, typeFilter int) *gorm.DB {
	query := scope.Apply(model.DB.Model(&model.Channel{}))
	query = model.ApplyChannelGroupFilter(query, group)
	query = applyChannelStatusFilter(query, statusFilter)
	if typeFilter >= 0 {
		query = query.Where("type = ?", typeFilter)
	}
	return query
}
