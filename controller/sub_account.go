package controller

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The sub-account routes are behind ChannelSupplierAuth and
// RequireExactRole(common.RoleChannelSupplierUser): the caller is a channel
// supplier, and each route reaches only the caller's own sub-accounts. Every
// write checks its target and parameters before it consumes a security proof,
// so a refused request never spends one.

// GetSubAccounts lists the caller's live sub-accounts, newest first, paged
// like the user list; keyword matches part of the username or display name.
func GetSubAccounts(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	items, total, err := model.ListSubAccounts(c.GetInt("id"), strings.TrimSpace(c.Query("keyword")), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

// GetSubAccountOptions lists every sub-account of the caller, deleted ones
// included, for the sub-account filters of its channels and bills.
func GetSubAccountOptions(c *gin.Context) {
	options, err := model.ListSubAccountOptions(c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, options)
}

// CreateSubAccount creates a sub-account of the caller and answers with its
// list row. The fields are checked as when an administrator creates a user,
// and a username any user has taken, deleted ones included, is refused.
func CreateSubAccount(c *gin.Context) {
	var request struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	user := model.User{Username: strings.TrimSpace(request.Username), DisplayName: request.DisplayName, Password: request.Password}
	if user.Username == "" || user.Password == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorT(c, "Invalid input {{error}}", map[string]any{"error": err.Error()})
		return
	}
	if user.DisplayName == "" {
		user.DisplayName = user.Username
	}
	exists, err := model.CheckUserExistOrDeleted(user.Username, "")
	if err != nil {
		common.SysLog(common.LogText("CheckUserExistOrDeleted error: %v", err))
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	if exists {
		common.ApiErrorT(c, "Username already exists or has been deleted")
		return
	}
	authorization := middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeSubAccountCreate})
	if authorization == nil {
		return
	}
	parentID := c.GetInt("id")
	if err := model.CreateSubAccount(parentID, &user); err != nil {
		respondSubAccountError(c, err)
		return
	}
	recordManageAuditFor(c, user.Id, "supplier.sub_account.create", map[string]any{
		"username":            user.Username,
		"id":                  user.Id,
		"verification_method": authorization.Method,
	})
	respondSubAccount(c, parentID, user.Id)
}

// UpdateSubAccountPassword sets a new password for a sub-account of the
// caller, as an administrator resets a user's: every session of the
// sub-account ends.
func UpdateSubAccountPassword(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request struct {
		Password string `json:"password"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := common.ValidateNewAccountPassword(request.Password); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	parentID := c.GetInt("id")
	subAccount, err := model.GetOwnedSubAccount(parentID, id)
	if err != nil {
		respondSubAccountError(c, err)
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeSubAccountUpdate, service.AdminUserContext{UserID: id})
	if authorization == nil {
		return
	}
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		locked, err := model.LockOwnedSubAccount(tx, parentID, id)
		if err != nil {
			return err
		}
		locked.Password = request.Password
		return locked.EditWithTx(tx, true)
	}); err != nil {
		respondSubAccountError(c, err)
		return
	}
	if _, err := model.RevokeAllUserSessions(id, "supplier_sub_account_password"); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.PublishUserAuthCache(id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, id, "supplier.sub_account.update_password", map[string]any{
		"username":            subAccount.Username,
		"id":                  id,
		"verification_method": authorization.Method,
	})
	common.ApiSuccess(c, nil)
}

// ManageSubAccount disables, enables, freezes or unfreezes a sub-account of
// the caller and answers with its list row. Disabling and enabling need a
// proof, freezing and unfreezing do not. A sub-account already in the asked
// state is left as it is: no proof is consumed and nothing is audited.
func ManageSubAccount(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request struct {
		Action string `json:"action"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	parentID := c.GetInt("id")
	action := request.Action
	if !slices.Contains([]string{"disable", "enable", "freeze", "unfreeze"}, action) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	subAccount, err := model.GetOwnedSubAccount(parentID, id)
	if err != nil {
		respondSubAccountError(c, err)
		return
	}
	if action == "freeze" || action == "unfreeze" {
		changed, err := model.SetSubAccountChannelsFrozen(parentID, id, action == "freeze", common.GetTimestamp())
		if err != nil {
			respondSubAccountError(c, err)
			return
		}
		if changed {
			recordManageAuditFor(c, id, "supplier.sub_account."+action, map[string]any{"username": subAccount.Username, "id": id})
		} else {
			markAuditLogged(c)
		}
		respondSubAccount(c, parentID, id)
		return
	}

	status := common.UserStatusDisabled
	if action == "enable" {
		status = common.UserStatusEnabled
	}
	if subAccount.Status == status {
		markAuditLogged(c)
		respondSubAccount(c, parentID, id)
		return
	}
	// The platform's disable comes first: only the platform lifts it.
	if status == common.UserStatusEnabled && subAccount.PlatformDisabledAt != 0 {
		respondSubAccountError(c, model.ErrSubAccountPlatformDisabled)
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeSubAccountManage, service.AdminUserManageContext{UserID: id, Action: action})
	if authorization == nil {
		return
	}
	authVersionChanged := false
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		locked, err := model.LockOwnedSubAccount(tx, parentID, id)
		if err != nil {
			return err
		}
		// The platform may have disabled it since it was read.
		if status == common.UserStatusEnabled && locked.PlatformDisabledAt != 0 {
			return model.ErrSubAccountPlatformDisabled
		}
		previousAuthVersion := locked.AuthVersion
		locked.Status = status
		if err := locked.UpdateWithTx(tx, false); err != nil {
			return err
		}
		authVersionChanged = locked.AuthVersion > previousAuthVersion
		return nil
	}); err != nil {
		respondSubAccountError(c, err)
		return
	}
	// What User.Update does for ManageUser: publish the new state and end the
	// sessions; then drop the cached API keys as ManageUser does.
	if err := model.PublishUserAuthCache(id); err != nil {
		common.ApiError(c, err)
		return
	}
	if authVersionChanged {
		if _, err := model.RevokeAllUserSessions(id, "supplier_sub_account_"+action); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if err := model.InvalidateUserTokensCache(id); err != nil {
		common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", id, err.Error()))
	}
	recordManageAuditFor(c, id, "supplier.sub_account."+action, map[string]any{
		"username":            subAccount.Username,
		"id":                  id,
		"verification_method": authorization.Method,
	})
	respondSubAccount(c, parentID, id)
}

// respondSubAccount answers with the list row of a sub-account of the caller.
func respondSubAccount(c *gin.Context, parentID, id int) {
	item, err := model.GetSubAccountListItem(parentID, id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

// respondSubAccountError answers a refusal of sub-account management with its
// fixed message, which the web console translates, and any other error as is.
func respondSubAccountError(c *gin.Context, err error) {
	for _, refusal := range []error{model.ErrSubAccountNotFound, model.ErrSubAccountProviderUnavailable, model.ErrSubAccountPlatformDisabled} {
		if errors.Is(err, refusal) {
			common.ApiErrorT(c, refusal.Error())
			return
		}
	}
	common.ApiError(c, err)
}
