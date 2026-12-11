package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// PlanChannelPushStatusActions plans only the status changes a sub-account
// synchronization makes. The site channels whose marker points at the site and
// whose local channel is one of targets go through the normal planning; only
// enable, disable, auto_disabled and unchanged actions that name a site channel
// are kept, and a site channel left with nothing gets an unchanged action
// instead. Nothing is created and no models are updated.
func PlanChannelPushStatusActions(siteID int, siteChannels []ChannelPushSiteChannel, targets []ChannelPushTargetChannel) []ChannelPushAction {
	targetByID := make(map[int]ChannelPushTargetChannel, len(targets))
	for _, target := range targets {
		targetByID[target.ID] = target
	}
	type pairedChannel struct {
		remote ChannelPushSiteChannel
		target ChannelPushTargetChannel
	}
	paired := make([]pairedChannel, 0, len(siteChannels))
	for _, remote := range siteChannels {
		markerSiteID, localID, ok := ParseChannelPushMarker(remote.Name)
		if !ok || markerSiteID != siteID {
			continue
		}
		target, ok := targetByID[localID]
		if !ok {
			continue
		}
		paired = append(paired, pairedChannel{remote: remote, target: target})
	}
	relevant := make([]ChannelPushSiteChannel, 0, len(paired))
	for _, pair := range paired {
		relevant = append(relevant, pair.remote)
	}

	statusByRemote := map[int]ChannelPushAction{}
	for _, action := range PlanChannelPushActions(siteID, relevant, targets, ChannelPushOwnership{}) {
		if action.RemoteChannelID <= 0 {
			continue
		}
		switch action.Category {
		case ChannelPushEnable, ChannelPushDisable, ChannelPushAutoDisabled, ChannelPushUnchanged:
			statusByRemote[action.RemoteChannelID] = action
		}
	}

	slices.SortFunc(paired, func(a, b pairedChannel) int {
		if a.target.ID != b.target.ID {
			return a.target.ID - b.target.ID
		}
		return a.remote.ID - b.remote.ID
	})
	actions := make([]ChannelPushAction, 0, len(paired))
	for _, pair := range paired {
		if action, ok := statusByRemote[pair.remote.ID]; ok {
			actions = append(actions, action)
			continue
		}
		actions = append(actions, ChannelPushAction{
			Category:          ChannelPushUnchanged,
			LocalChannelID:    pair.target.ID,
			LocalChannelName:  pair.target.Name,
			RemoteChannelID:   pair.remote.ID,
			RemoteChannelName: pair.remote.Name,
			RemoteStatus:      pair.remote.Status,
			SubAccountUserID:  pair.target.SubAccountUserID,
			SubAccountFrozen:  pair.target.SubAccountFrozen,
			Result:            "skipped",
		})
	}
	return actions
}

// ExecuteChannelPushSubAccountSync performs one claimed sub-account
// synchronization against its site and always finishes the record, whatever
// happens on the way (see finishChannelPushRunWithRetry). Once the result is
// saved, the registration is settled in the same retry loop, so a failure
// queues the next attempt.
func ExecuteChannelPushSubAccountSync(ctx context.Context, run *model.ChannelPushRun, options ChannelPushClientOptions) {
	defer finishChannelPushRunWithRetry(run, options, func(now int64) error {
		return model.SettleChannelPushSubAccountSync(run, now, func(attempts int) time.Duration {
			return syncRetryDelay(attempts, 0)
		})
	})

	if abort := performChannelPushSubAccountSync(ctx, run, options); abort != nil {
		channelPushAbortRun(run, abort)
	}
}

// performChannelPushSubAccountSync checks that the synchronization is still
// needed, reads both sides, and applies the status changes. It returns the
// reason when the run stops before executing any action; a run with nothing to
// sync is finished as a success with its own message.
func performChannelPushSubAccountSync(ctx context.Context, run *model.ChannelPushRun, options ChannelPushClientOptions) *common.Message {
	notNeeded := func() *common.Message {
		message, err := common.Marshal(common.NewMessage("No synchronization needed"))
		if err != nil {
			return channelPushInternalError(err)
		}
		run.Status = model.ChannelPushRunSuccess
		run.ErrorMessage = string(message)
		return nil
	}

	site, abort := channelPushSiteForRun(run.SiteId)
	if abort != nil {
		return abort
	}

	// A user that no longer exists, or is not a sub-account, has no channels
	// to sync.
	subAccount, err := model.GetChannelPushSubAccount(run.SubAccountUserId)
	if errors.Is(err, model.ErrSubAccountNotFound) {
		return notNeeded()
	}
	if err != nil {
		return channelPushInternalError(err)
	}
	if subAccount.Role != common.RoleSupplierSubAccountUser {
		return notNeeded()
	}
	active, err := model.ActiveChannelSuppliers([]int{subAccount.ParentUserId})
	if err != nil {
		return channelPushInternalError(err)
	}
	parentUsername, parentActive := active[subAccount.ParentUserId]
	// A freeze only disables, so it goes on after the sub-account was deleted
	// or its provider stopped being a channel supplier: the channels pushed
	// earlier must not stay enabled on the site. An unfreeze restores only the
	// channels of a live sub-account whose provider still pushes to the site;
	// those of any other site stay as the site has them.
	if run.RunType == model.ChannelPushRunTypeSubAccountUnfreeze {
		if subAccount.DeletedAt.Valid || !parentActive {
			return notNeeded()
		}
		hasSupplier, err := model.ChannelPushSiteHasSupplier(run.SiteId, subAccount.ParentUserId)
		if err != nil {
			return channelPushInternalError(err)
		}
		if !hasSupplier {
			return notNeeded()
		}
	}

	client := NewChannelPushClient(site, options)
	siteChannels, err := client.ListChannels(ctx)
	if err != nil {
		return channelPushListFailureMessage(err)
	}
	fetchedAt := common.GetTimestamp()

	channels, err := model.ChannelPushSupplierChannels([]int{subAccount.Id})
	if err != nil {
		return channelPushInternalError(err)
	}
	targets := make([]ChannelPushTargetChannel, 0, len(channels))
	for _, channel := range channels {
		targets = append(targets, ChannelPushTargetChannel{
			ID:                 channel.Id,
			Name:               channel.Name,
			Type:               channel.Type,
			SupplierUserID:     subAccount.ParentUserId,
			SupplierUsername:   parentUsername,
			SubAccountUserID:   subAccount.Id,
			SubAccountUsername: subAccount.Username,
			SubAccountFrozen:   run.RunType == model.ChannelPushRunTypeSubAccountFreeze,
			Status:             channel.Status,
			Models:             channel.Models,
		})
	}

	actions := PlanChannelPushStatusActions(run.SiteId, siteChannels, targets)
	for i := range actions {
		executeChannelPushAction(ctx, client, run, &actions[i])
	}
	if err := fillChannelPushRunResult(run, siteChannels, fetchedAt, targets, actions); err != nil {
		return channelPushInternalError(err)
	}
	return nil
}
