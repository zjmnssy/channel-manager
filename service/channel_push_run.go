package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	// channelPushMaxDetailLength bounds a failure detail stored with a run, in characters.
	channelPushMaxDetailLength = 500
	// channelPushFinishRetries is how many more times a run's result is saved after a failure.
	channelPushFinishRetries = 5
)

// Setting keys that bind a channel to plugins of this platform; the site has
// no such plugin instances and rejects them.
var channelPushPluginSettingKeys = []string{"task_plugin_key", "task_extend_plugin_keys", "request_plugins"}

type channelPushSiteSnapshot struct {
	FetchedAt int64                    `json:"fetched_at"`
	Channels  []ChannelPushSiteChannel `json:"channels"`
}

// ExecuteChannelPushRun performs one claimed run against its site and always
// finishes the record, whatever happens on the way (see
// finishChannelPushRunWithRetry).
func ExecuteChannelPushRun(ctx context.Context, run *model.ChannelPushRun, options ChannelPushClientOptions) {
	defer finishChannelPushRunWithRetry(run, options, nil)

	if abort := performChannelPushRun(ctx, run, options); abort != nil {
		channelPushAbortRun(run, abort)
	}
}

// finishChannelPushRunWithRetry ends the execution of a claimed run, whatever
// happened on the way: a panic of the execution fails the run, then its result
// is saved, retried with backoff. Once the result is saved, after, when given,
// runs with the same finish time in the same retry loop, so its failure is
// retried too. A run that still cannot be finished stays in running until the
// scheduler's next scan fails it. Defer it directly: recover works only there.
func finishChannelPushRunWithRetry(run *model.ChannelPushRun, options ChannelPushClientOptions, after func(now int64) error) {
	if recovered := recover(); recovered != nil {
		channelPushAbortRun(run, channelPushInternalError(fmt.Errorf("%v", recovered)))
	}
	sleep := options.Sleep
	if sleep == nil {
		sleep = channelPushSleep
	}
	for retry := 0; ; retry++ {
		now := common.GetTimestamp()
		err := model.FinishChannelPushRun(run, now)
		if err == nil && after != nil {
			err = after(now)
		}
		if err == nil {
			return
		}
		if run.RunType == model.ChannelPushRunTypeTask {
			common.SysError(common.LogText("channel push run could not be finished: run=%d attempt=%d error=%v", run.Id, retry+1, err))
		} else {
			common.SysError(common.LogText("channel push sub-account sync could not be finished: run=%d attempt=%d error=%v", run.Id, retry+1, err))
		}
		if retry == channelPushFinishRetries {
			return
		}
		// The run's own context may have ended; the result must still be saved.
		_ = sleep(context.Background(), min(time.Second<<retry, channelPushMaxBackoff))
	}
}

// channelPushAbortRun marks a run that stopped before its actions as failed.
func channelPushAbortRun(run *model.ChannelPushRun, reason *common.Message) {
	run.Status = model.ChannelPushRunFailed
	encoded, err := common.Marshal(reason)
	if err != nil {
		run.ErrorMessage = ""
		return
	}
	run.ErrorMessage = string(encoded)
}

// channelPushInternalError is the reason recorded for a failure of this
// platform, with its detail truncated.
func channelPushInternalError(err error) *common.Message {
	return common.NewMessage("Internal error: {{detail}}", map[string]any{"detail": truncateText(err.Error(), channelPushMaxDetailLength)})
}

// channelPushSiteForRun reads the site of a run, or returns the reason the run
// stops instead: the site does not exist, is disabled, or is signed in as a
// common user.
func channelPushSiteForRun(siteID int) (*model.ThirdPartySite, *common.Message) {
	site, err := model.GetChannelPushSite(siteID)
	if errors.Is(err, model.ErrThirdPartySiteNotFound) {
		return nil, common.NewMessage("Site does not exist")
	}
	if err != nil {
		return nil, channelPushInternalError(err)
	}
	if site.IsDisabled() {
		return nil, common.NewMessage(model.ErrThirdPartySiteDisabled.Error())
	}
	if site.IsCommonUser() {
		return nil, common.NewMessage(model.ErrChannelPushSiteNotAdmin.Error())
	}
	return site, nil
}

// channelPushListFailureMessage is the reason a run stops when the site's
// channel list cannot be read. A site failure carries its own detail; anything
// else says what was wrong with the list.
func channelPushListFailureMessage(err error) *common.Message {
	detail := err.Error()
	var remoteErr *ChannelPushRemoteError
	if errors.As(err, &remoteErr) {
		detail = remoteErr.Detail
	}
	return common.NewMessage("The site's channel list could not be read completely: {{detail}}",
		map[string]any{"detail": truncateText(detail, channelPushMaxDetailLength)})
}

// performChannelPushRun reads both sides, plans and executes the actions, and
// fills the run's details and counts. It returns the reason when the run
// stops before executing any action.
func performChannelPushRun(ctx context.Context, run *model.ChannelPushRun, options ChannelPushClientOptions) *common.Message {
	site, abort := channelPushSiteForRun(run.SiteId)
	if abort != nil {
		return abort
	}

	// The targets are read before the site's channels. A sub-account frozen
	// after this read still has its channels planned as before; each enable or
	// create of one of them checks the freeze again.
	var refs []model.ChannelPushSupplierRef
	if err := common.UnmarshalJsonStr(run.Suppliers, &refs); err != nil {
		return channelPushInternalError(err)
	}
	supplierIDs := make([]int, 0, len(refs))
	for _, ref := range refs {
		supplierIDs = append(supplierIDs, ref.Id)
	}
	active, err := model.ActiveChannelSuppliers(supplierIDs)
	if err != nil {
		return channelPushInternalError(err)
	}
	activeIDs := make([]int, 0, len(active))
	for _, id := range supplierIDs {
		if _, ok := active[id]; ok {
			activeIDs = append(activeIDs, id)
		}
	}
	subAccounts, err := model.ChannelPushSupplierSubAccounts(activeIDs)
	if err != nil {
		return channelPushInternalError(err)
	}
	creatorIDs := slices.Clone(activeIDs)
	for id := range subAccounts {
		creatorIDs = append(creatorIDs, id)
	}
	channels, err := model.ChannelPushSupplierChannels(creatorIDs)
	if err != nil {
		return channelPushInternalError(err)
	}
	targets := make([]ChannelPushTargetChannel, 0, len(channels))
	inTargets := make(map[int]bool, len(channels))
	for _, channel := range channels {
		target := ChannelPushTargetChannel{
			ID:               channel.Id,
			Name:             channel.Name,
			Type:             channel.Type,
			SupplierUserID:   channel.CreatorUserId,
			SupplierUsername: active[channel.CreatorUserId],
			Status:           channel.Status,
			Models:           channel.Models,
		}
		if subAccount, ok := subAccounts[channel.CreatorUserId]; ok {
			target.SupplierUserID = subAccount.ParentUserID
			target.SupplierUsername = active[subAccount.ParentUserID]
			target.SubAccountUserID = subAccount.UserID
			target.SubAccountUsername = subAccount.Username
			target.SubAccountFrozen = subAccount.Frozen
		}
		targets = append(targets, target)
		inTargets[channel.Id] = true
	}

	client := NewChannelPushClient(site, options)
	siteChannels, err := client.ListChannels(ctx)
	if err != nil {
		return channelPushListFailureMessage(err)
	}
	fetchedAt := common.GetTimestamp()

	otherTaskIDs, err := model.ChannelPushOtherTaskChannelIDs(run.SiteId, run.TaskId)
	if err != nil {
		return channelPushInternalError(err)
	}
	markedIDs := []int{}
	for _, remote := range siteChannels {
		markerSiteID, localID, ok := ParseChannelPushMarker(remote.Name)
		if ok && markerSiteID == run.SiteId && !inTargets[localID] {
			markedIDs = append(markedIDs, localID)
		}
	}
	existingIDs, err := model.ExistingChannelIDs(markedIDs)
	if err != nil {
		return channelPushInternalError(err)
	}

	actions := PlanChannelPushActions(run.SiteId, siteChannels, targets, ChannelPushOwnership{
		OtherTaskChannelIDs: otherTaskIDs,
		ExistingChannelIDs:  existingIDs,
	})
	for i := range actions {
		executeChannelPushAction(ctx, client, run, &actions[i])
	}
	if err := fillChannelPushRunResult(run, siteChannels, fetchedAt, targets, actions); err != nil {
		return channelPushInternalError(err)
	}
	return nil
}

// fillChannelPushRunResult stores the three details of a run that executed its
// actions, counts the actions by category, and sets the run's status. The site
// snapshot is the site as listed at fetchedAt, before the actions. A normal
// push and a sub-account synchronization share it.
func fillChannelPushRunResult(run *model.ChannelPushRun, siteChannels []ChannelPushSiteChannel, fetchedAt int64, targets []ChannelPushTargetChannel, actions []ChannelPushAction) error {
	siteSnapshot, err := common.Marshal(channelPushSiteSnapshot{FetchedAt: fetchedAt, Channels: siteChannels})
	if err != nil {
		return err
	}
	targetSnapshot, err := common.Marshal(targets)
	if err != nil {
		return err
	}
	actionsJSON, err := common.Marshal(actions)
	if err != nil {
		return err
	}

	run.SiteChannelCount = len(siteChannels)
	run.TargetChannelCount = len(targets)
	run.UnchangedCount, run.EnableCount, run.DisableCount, run.UpdateModelsCount = 0, 0, 0, 0
	run.CreateCount, run.OrphanCount, run.AutoDisabledCount, run.UnsupportedCount = 0, 0, 0, 0
	run.FailedActionCount = 0
	for _, action := range actions {
		switch action.Category {
		case ChannelPushUnchanged:
			run.UnchangedCount++
		case ChannelPushEnable:
			run.EnableCount++
		case ChannelPushDisable:
			run.DisableCount++
		case ChannelPushUpdateModels:
			run.UpdateModelsCount++
		case ChannelPushCreate:
			run.CreateCount++
		case ChannelPushOrphan:
			run.OrphanCount++
		case ChannelPushAutoDisabled:
			run.AutoDisabledCount++
		case ChannelPushUnsupported:
			run.UnsupportedCount++
		}
		if action.Result == "failed" {
			run.FailedActionCount++
		}
	}
	run.SiteSnapshot = model.LongText(siteSnapshot)
	run.TargetSnapshot = model.LongText(targetSnapshot)
	run.Actions = model.LongText(actionsJSON)
	run.ErrorMessage = ""
	run.Status = model.ChannelPushRunSuccess
	if run.FailedActionCount > 0 {
		run.Status = model.ChannelPushRunPartial
	}
	return nil
}

// executeChannelPushAction calls the site for one pending action and records
// its result on the action. A channel of a sub-account is neither enabled nor
// created once the sub-account's channels are frozen, even if they were not
// when the action was planned.
func executeChannelPushAction(ctx context.Context, client *ChannelPushClient, run *model.ChannelPushRun, action *ChannelPushAction) {
	if action.Result != "pending" {
		return
	}
	if action.SubAccountUserID > 0 && (action.Category == ChannelPushEnable || action.Category == ChannelPushCreate) {
		frozen, err := model.SubAccountChannelsFrozen(action.SubAccountUserID)
		if err != nil {
			action.Result = "failed"
			action.Error = channelPushInternalError(err)
			return
		}
		if frozen {
			action.Result = "skipped"
			action.Error = common.NewMessage("The sub-account's channels are frozen")
			return
		}
	}
	var err error
	switch action.Category {
	case ChannelPushEnable, ChannelPushDisable:
		err = client.SetStatus(ctx, action.RemoteChannelID, action.StatusTo)
	case ChannelPushUpdateModels:
		err = client.UpdateModels(ctx, action.RemoteChannelID, action.Models)
	case ChannelPushCreate:
		var body map[string]any
		body, action.Error = buildChannelPushCreateBody(run, action)
		if action.Error != nil {
			action.Result = "failed"
			return
		}
		action.RemoteChannelID, err = client.CreateChannel(ctx, body)
		if err == nil {
			action.RemoteChannelName = body["channel"].(map[string]any)["name"].(string)
		}
	default:
		action.Result = "skipped"
		return
	}
	if err == nil {
		action.Result = "success"
		return
	}
	action.Result = "failed"
	var remoteErr *ChannelPushRemoteError
	if errors.As(err, &remoteErr) {
		action.Error = remoteErr.Message()
		return
	}
	action.Error = channelPushInternalError(err)
}

// buildChannelPushCreateBody reads the local channel with its key and builds
// the site's create request. The returned message explains why it cannot be built.
func buildChannelPushCreateBody(run *model.ChannelPushRun, action *ChannelPushAction) (map[string]any, *common.Message) {
	local, err := model.GetChannelPushChannelForCreate(action.LocalChannelID)
	if err != nil {
		return nil, common.NewMessage("The local channel could not be read: {{detail}}",
			map[string]any{"detail": truncateText(err.Error(), channelPushMaxDetailLength)})
	}
	if strings.TrimSpace(local.Key) == "" {
		return nil, common.NewMessage("The local channel has no key")
	}

	channel := map[string]any{
		"type":                local.Type,
		"key":                 local.Key,
		"openai_organization": local.OpenAIOrganization,
		"test_model":          local.TestModel,
		"base_url":            local.BaseURL,
		"other":               local.Other,
		"models":              action.Models,
		"model_mapping":       local.ModelMapping,
		"status_code_mapping": local.StatusCodeMapping,
		"priority":            local.Priority,
		"weight":              local.Weight,
		"auto_ban":            local.AutoBan,
		"param_override":      local.ParamOverride,
		"header_override":     local.HeaderOverride,
		"settings":            local.OtherSettings,
		"name":                BuildChannelPushRemoteName(local.Name, run.SiteId, local.Id),
		"group":               run.TargetGroup,
		"status":              1,
	}
	if local.Setting != nil && strings.TrimSpace(*local.Setting) != "" {
		// A setting that is not a JSON object is unusable here as well; leave it out.
		var setting map[string]any
		if common.UnmarshalJsonStr(*local.Setting, &setting) == nil {
			for _, key := range channelPushPluginSettingKeys {
				delete(setting, key)
			}
			if len(setting) > 0 {
				encoded, err := common.Marshal(setting)
				if err != nil {
					return nil, channelPushInternalError(err)
				}
				channel["setting"] = string(encoded)
			}
		}
	}

	body := map[string]any{"mode": "single", "channel": channel}
	if local.ChannelInfo.IsMultiKey {
		body["mode"] = "multi_to_single"
		body["multi_key_mode"] = string(local.ChannelInfo.MultiKeyMode)
	}
	return body, nil
}
