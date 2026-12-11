package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const subAccountManagePassword = "sub-account-manage-password"

// subAccountActor is a user signed in to the dashboard: its access token and
// the session identity its security proofs are bound to.
type subAccountActor struct {
	user     *model.User
	token    string
	identity service.AuthIdentity
}

// setupSubAccountTest serves the sub-account routes, the administrator's user
// management, sign-in and the profile read behind their real gates, on the
// channel push fixture's database (PostgreSQL with TEST_CHANNEL_SQL_DSN).
func setupSubAccountTest(t *testing.T) (*gorm.DB, *gin.Engine) {
	t.Helper()
	db := setupChannelPushTest(t)
	tables := []any{&model.ChannelPushSubAccountSync{}, &model.UserSession{}, &model.AuthFlow{}, &model.TwoFA{}, &model.TwoFABackupCode{},
		&model.PasskeyCredential{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.Log{}}
	require.NoError(t, db.AutoMigrate(tables...))
	clearTables := func() {
		for _, table := range tables {
			// A fresh session per table: GORM reuses the Statement of a stored session, so every Delete would hit the first table.
			require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
		}
	}
	clearTables()
	t.Cleanup(clearTables)
	previousSecret, previousQuota := common.SessionSecret, common.QuotaForNewUser
	previousPasswordLogin, previousEncryption := common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled
	common.SessionSecret = "sub-account-test-secret"
	common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = true, false
	// A user created as on sign-up would get this quota and a log saying so.
	common.QuotaForNewUser = 500
	t.Cleanup(func() {
		common.SessionSecret, common.QuotaForNewUser = previousSecret, previousQuota
		common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = previousPasswordLogin, previousEncryption
	})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api")
	api.POST("/user/login", Login)
	api.GET("/user/self", middleware.UserAuth(), GetSelf)
	api.POST("/user/manage", middleware.AdminAuth(), ManageUser)
	subAccountRoute := api.Group("/sub_account", middleware.ChannelSupplierAuth(), middleware.RequireExactRole(common.RoleChannelSupplierUser))
	subAccountRoute.GET("/", GetSubAccounts)
	subAccountRoute.GET("/options", GetSubAccountOptions)
	subAccountRoute.POST("/", CreateSubAccount)
	subAccountRoute.PUT("/:id/password", UpdateSubAccountPassword)
	subAccountRoute.POST("/:id/manage", ManageSubAccount)
	return db, router
}

// createSubAccountActor creates an enabled user with subAccountManagePassword
// and signs it in. A provider sub-account needs its parent created first.
func createSubAccountActor(t *testing.T, db *gorm.DB, username string, role int, parentID int) subAccountActor {
	t.Helper()
	password, err := common.Password2Hash(subAccountManagePassword)
	require.NoError(t, err)
	user := &model.User{Username: username, DisplayName: username + "-name", Password: password, Role: role, Status: common.UserStatusEnabled,
		Group: "default", AuthVersion: 1, AffCode: username, ParentUserId: parentID}
	require.NoError(t, db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "sub-account-test")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	return subAccountActor{user: user, token: bundle.AccessToken, identity: identity}
}

// proof signs a security proof for the operation, as if the actor had just
// verified its password. context is nil for a scope without one.
func (actor subAccountActor) proof(t *testing.T, scope string, context any) string {
	t.Helper()
	operation := service.VerificationOperation{Scope: scope}
	if context != nil {
		payload, err := common.Marshal(context)
		require.NoError(t, err)
		operation.Context = payload
	}
	return issueSecurityEnrollmentProof(t, actor.identity, operation, service.VerificationMethodPassword)
}

func subAccountCall(t *testing.T, router http.Handler, actor subAccountActor, method, path, proof, body string) (int, securityEnrollmentResponse) {
	t.Helper()
	response := accessTokenRequest(router, method, path, actor.token, proof, body)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result), response.Body.String())
	return response.Code, result
}

// subAccountSignIn reports only whether a password sign-in worked: its
// response carries a usable token, so it is never printed.
func subAccountSignIn(t *testing.T, router http.Handler, username, password string) bool {
	t.Helper()
	body, err := common.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var result struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return result.Success
}

// countSubAccountAudits counts the audit records of an action, or all of them
// for an empty action.
func countSubAccountAudits(t *testing.T, db *gorm.DB, action string) int64 {
	t.Helper()
	query := db.Model(&model.AuditLog{})
	if action != "" {
		query = query.Where("action = ?", action)
	}
	var count int64
	require.NoError(t, query.Count(&count).Error)
	return count
}

func countConsumedProofs(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&model.AuthFlow{}).Where("consumed_at IS NOT NULL").Count(&count).Error)
	return count
}

// TestCreateSubAccount: a provider creates a sub-account only with a proof.
// The sub-account is enabled, belongs to the provider and starts without the
// sign-up quota and its log. A username already taken, also by a deleted user,
// is refused before the proof is spent.
func TestCreateSubAccount(t *testing.T) {
	db, router := setupSubAccountTest(t)
	provider := createSubAccountActor(t, db, "create-provider", common.RoleChannelSupplierUser, 0)
	gone := &model.User{Username: "gone-user", Password: "unused-password", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "gone-user"}
	require.NoError(t, db.Create(gone).Error)
	require.NoError(t, db.Delete(gone).Error)
	createBody := func(username string) string {
		return fmt.Sprintf(`{"username":%q,"display_name":"Created Sub","password":"created-sub-password"}`, username)
	}

	status, result := subAccountCall(t, router, provider, http.MethodPost, "/api/sub_account/", "", createBody("created-sub"))
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "SECURITY_PROOF_REQUIRED", result.Code)
	var count int64
	require.NoError(t, db.Unscoped().Model(&model.User{}).Where("username = ?", "created-sub").Count(&count).Error)
	assert.Zero(t, count)

	proof := provider.proof(t, service.VerificationScopeSubAccountCreate, nil)
	_, result = subAccountCall(t, router, provider, http.MethodPost, "/api/sub_account/", proof, createBody("created-sub"))
	require.True(t, result.Success, result.Message)
	var created model.User
	require.NoError(t, db.Where("username = ?", "created-sub").First(&created).Error)
	assert.Equal(t, common.RoleSupplierSubAccountUser, created.Role)
	assert.Equal(t, provider.user.Id, created.ParentUserId)
	assert.Equal(t, common.UserStatusEnabled, created.Status)
	assert.Zero(t, created.Quota)
	assert.Equal(t, "Created Sub", created.DisplayName)
	assert.Equal(t, "default", created.Group)
	assert.True(t, common.ValidatePasswordAndHash("created-sub-password", created.Password))
	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ?", created.Id).Count(&logs).Error)
	assert.Zero(t, logs, "a sub-account gets no sign-up bonus")
	var item model.SubAccountListItem
	require.NoError(t, common.Unmarshal(result.Data, &item))
	assert.Equal(t, created.Id, item.Id)

	var audit model.AuditLog
	require.NoError(t, db.Where("action = ?", "supplier.sub_account.create").First(&audit).Error)
	assert.Equal(t, provider.user.Id, audit.UserId)
	require.NotNil(t, audit.Other.Op)
	params, err := common.Marshal(audit.Other.Op.Params)
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"username":"created-sub","id":%d,"target_user_id":%d,"verification_method":"password"}`, created.Id, created.Id), string(params))
	auditJSON, err := common.Marshal(audit)
	require.NoError(t, err)
	for _, secret := range []string{"created-sub-password", proof, provider.token} {
		assert.NotContains(t, string(auditJSON), secret)
	}

	for _, username := range []string{"created-sub", "gone-user"} {
		proof := provider.proof(t, service.VerificationScopeSubAccountCreate, nil)
		_, result := subAccountCall(t, router, provider, http.MethodPost, "/api/sub_account/", proof, createBody(username))
		assert.False(t, result.Success, username)
		assert.Equal(t, "Username already exists or has been deleted", result.MessageKey, username)
	}
	assert.EqualValues(t, 1, countConsumedProofs(t, db), "a refused creation spends no proof")
}

// TestSubAccountOwnership: a provider reaches only its own live sub-accounts.
// Any other user, another provider's sub-account included, does not exist for
// it: the refusal comes before a proof is spent and changes nothing. The list
// holds the provider's live sub-accounts, and the options its deleted ones too.
func TestSubAccountOwnership(t *testing.T) {
	db, router := setupSubAccountTest(t)
	providerA := createSubAccountActor(t, db, "owner-a", common.RoleChannelSupplierUser, 0)
	providerB := createSubAccountActor(t, db, "owner-b", common.RoleChannelSupplierUser, 0)
	subA := createSubAccountActor(t, db, "owner-a-sub", common.RoleSupplierSubAccountUser, providerA.user.Id)
	goneA := createSubAccountActor(t, db, "owner-a-gone", common.RoleSupplierSubAccountUser, providerA.user.Id)
	require.NoError(t, db.Delete(goneA.user).Error)
	subB := createSubAccountActor(t, db, "owner-b-sub", common.RoleSupplierSubAccountUser, providerB.user.Id)

	targets := []*model.User{subB.user, goneA.user, providerB.user}
	for _, target := range targets {
		for _, test := range []struct {
			name, method, path, body, proof string
		}{
			{"password", http.MethodPut, fmt.Sprintf("/api/sub_account/%d/password", target.Id), `{"password":"replacement-password"}`,
				providerA.proof(t, service.VerificationScopeSubAccountUpdate, service.AdminUserContext{UserID: target.Id})},
			{"disable", http.MethodPost, fmt.Sprintf("/api/sub_account/%d/manage", target.Id), `{"action":"disable"}`,
				providerA.proof(t, service.VerificationScopeSubAccountManage, service.AdminUserManageContext{UserID: target.Id, Action: "disable"})},
			{"freeze", http.MethodPost, fmt.Sprintf("/api/sub_account/%d/manage", target.Id), `{"action":"freeze"}`, ""},
		} {
			t.Run(target.Username+" "+test.name, func(t *testing.T) {
				status, result := subAccountCall(t, router, providerA, test.method, test.path, test.proof, test.body)
				assert.Equal(t, http.StatusOK, status)
				assert.False(t, result.Success)
				assert.Equal(t, "Sub-account does not exist", result.MessageKey)
			})
		}
	}
	assert.Zero(t, countConsumedProofs(t, db), "an ownership refusal spends no proof")
	for _, target := range targets {
		var stored model.User
		require.NoError(t, db.Unscoped().First(&stored, target.Id).Error)
		assert.Equal(t, common.UserStatusEnabled, stored.Status, target.Username)
		assert.Zero(t, stored.ChannelsFrozenAt, target.Username)
		assert.EqualValues(t, 1, stored.AuthVersion, target.Username)
		assert.True(t, common.ValidatePasswordAndHash(subAccountManagePassword, stored.Password), target.Username)
	}
	var syncs int64
	require.NoError(t, db.Model(&model.ChannelPushSubAccountSync{}).Count(&syncs).Error)
	assert.Zero(t, syncs)
	status, _ := subAccountCall(t, router, subB, http.MethodGet, "/api/user/self", "", "")
	assert.Equal(t, http.StatusOK, status)

	_, result := subAccountCall(t, router, providerA, http.MethodGet, "/api/sub_account/?p=1&page_size=10", "", "")
	require.True(t, result.Success, result.Message)
	var page struct {
		Total int                        `json:"total"`
		Items []model.SubAccountListItem `json:"items"`
	}
	require.NoError(t, common.Unmarshal(result.Data, &page))
	assert.Equal(t, 1, page.Total)
	require.Len(t, page.Items, 1)
	assert.Equal(t, subA.user.Id, page.Items[0].Id)

	_, result = subAccountCall(t, router, providerA, http.MethodGet, "/api/sub_account/options", "", "")
	require.True(t, result.Success, result.Message)
	var options []model.SubAccountOption
	require.NoError(t, common.Unmarshal(result.Data, &options))
	assert.Equal(t, []model.SubAccountOption{
		{Id: subA.user.Id, Username: "owner-a-sub", DisplayName: "owner-a-sub-name"},
		{Id: goneA.user.Id, Username: "owner-a-gone", DisplayName: "owner-a-gone-name", Deleted: true},
	}, options)

	ids, err := model.SubAccountIDs(providerA.user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, []int{subA.user.Id}, ids)
	ids, err = model.SubAccountIDs(providerA.user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, []int{subA.user.Id, goneA.user.Id}, ids)
}

// TestUpdateSubAccountPasswordRevokesSessions: the provider sets a new
// password for its sub-account with a proof bound to it. A password the policy
// rejects is refused before the proof is spent. The change ends the
// sub-account's sessions, and only the new password signs it in.
func TestUpdateSubAccountPasswordRevokesSessions(t *testing.T) {
	db, router := setupSubAccountTest(t)
	provider := createSubAccountActor(t, db, "password-provider", common.RoleChannelSupplierUser, 0)
	sub := createSubAccountActor(t, db, "password-sub", common.RoleSupplierSubAccountUser, provider.user.Id)
	status, _ := subAccountCall(t, router, sub, http.MethodGet, "/api/user/self", "", "")
	require.Equal(t, http.StatusOK, status)

	path := fmt.Sprintf("/api/sub_account/%d/password", sub.user.Id)
	proof := provider.proof(t, service.VerificationScopeSubAccountUpdate, service.AdminUserContext{UserID: sub.user.Id})
	_, result := subAccountCall(t, router, provider, http.MethodPut, path, proof, `{"password":"short"}`)
	assert.False(t, result.Success)
	assert.Equal(t, "PASSWORD_POLICY_REJECTED", result.Code)

	_, result = subAccountCall(t, router, provider, http.MethodPut, path, proof, `{"password":"replacement-password"}`)
	require.True(t, result.Success, result.Message)
	status, _ = subAccountCall(t, router, sub, http.MethodGet, "/api/user/self", "", "")
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.False(t, subAccountSignIn(t, router, "password-sub", subAccountManagePassword))
	assert.True(t, subAccountSignIn(t, router, "password-sub", "replacement-password"))

	var audit model.AuditLog
	require.NoError(t, db.Where("action = ?", "supplier.sub_account.update_password").First(&audit).Error)
	assert.Equal(t, provider.user.Id, audit.UserId)
	require.NotNil(t, audit.Other.Op)
	params, err := common.Marshal(audit.Other.Op.Params)
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"username":"password-sub","id":%d,"target_user_id":%d,"verification_method":"password"}`, sub.user.Id, sub.user.Id), string(params))
	auditJSON, err := common.Marshal(audit)
	require.NoError(t, err)
	for _, secret := range []string{"replacement-password", proof, provider.token} {
		assert.NotContains(t, string(auditJSON), secret)
	}
}

// TestDisableEnableSubAccount: the provider's disable ends the sub-account's
// sessions without setting the platform's mark, and repeating it needs no
// proof and leaves no audit. Once the platform disabled the sub-account, its
// provider cannot enable it until the platform enables it again.
func TestDisableEnableSubAccount(t *testing.T) {
	db, router := setupSubAccountTest(t)
	root := createSubAccountActor(t, db, "status-root", common.RoleRootUser, 0)
	provider := createSubAccountActor(t, db, "status-provider", common.RoleChannelSupplierUser, 0)
	sub := createSubAccountActor(t, db, "status-sub", common.RoleSupplierSubAccountUser, provider.user.Id)
	path := fmt.Sprintf("/api/sub_account/%d/manage", sub.user.Id)
	manage := func(action string, withProof bool) securityEnrollmentResponse {
		t.Helper()
		proof := ""
		if withProof {
			proof = provider.proof(t, service.VerificationScopeSubAccountManage, service.AdminUserManageContext{UserID: sub.user.Id, Action: action})
		}
		_, result := subAccountCall(t, router, provider, http.MethodPost, path, proof, fmt.Sprintf(`{"action":%q}`, action))
		return result
	}
	platformManage := func(action string) {
		t.Helper()
		proof := root.proof(t, service.VerificationScopeAdminUserManage, service.AdminUserManageContext{UserID: sub.user.Id, Action: action})
		_, result := subAccountCall(t, router, root, http.MethodPost, "/api/user/manage", proof, fmt.Sprintf(`{"id":%d,"action":%q}`, sub.user.Id, action))
		require.True(t, result.Success, result.Message)
	}
	stored := func() model.User {
		t.Helper()
		var user model.User
		require.NoError(t, db.First(&user, sub.user.Id).Error)
		return user
	}

	result := manage("disable", true)
	require.True(t, result.Success, result.Message)
	var item model.SubAccountListItem
	require.NoError(t, common.Unmarshal(result.Data, &item))
	assert.Equal(t, common.UserStatusDisabled, item.Status)
	assert.False(t, item.PlatformDisabled)
	assert.Equal(t, common.UserStatusDisabled, stored().Status)
	assert.Zero(t, stored().PlatformDisabledAt)
	status, _ := subAccountCall(t, router, sub, http.MethodGet, "/api/user/self", "", "")
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.EqualValues(t, 1, countSubAccountAudits(t, db, "supplier.sub_account.disable"))

	audits := countSubAccountAudits(t, db, "")
	result = manage("disable", false)
	require.True(t, result.Success, result.Message)
	assert.Equal(t, audits, countSubAccountAudits(t, db, ""), "repeating a disable leaves no audit")

	platformManage("disable")
	require.NotZero(t, stored().PlatformDisabledAt)
	consumed := countConsumedProofs(t, db)
	result = manage("enable", true)
	assert.False(t, result.Success)
	assert.Equal(t, "The sub-account was disabled by the platform and cannot be enabled", result.MessageKey)
	assert.Equal(t, common.UserStatusDisabled, stored().Status)
	assert.Equal(t, consumed, countConsumedProofs(t, db), "the refusal spends no proof")

	platformManage("enable")
	for _, action := range []string{"disable", "enable"} {
		result = manage(action, true)
		require.True(t, result.Success, result.Message)
	}
	assert.Equal(t, common.UserStatusEnabled, stored().Status)
	assert.Zero(t, stored().PlatformDisabledAt)
	assert.True(t, subAccountSignIn(t, router, "status-sub", subAccountManagePassword))
	assert.EqualValues(t, 2, countSubAccountAudits(t, db, "supplier.sub_account.disable"))
	assert.EqualValues(t, 1, countSubAccountAudits(t, db, "supplier.sub_account.enable"))
}

// TestFreezeSubAccountRegistersSyncs: freezing needs no proof. It registers a
// pending synchronization on every site that is not deleted, whatever its
// state. Repeating it changes nothing, and unfreezing resets every
// registration but keeps its last run.
func TestFreezeSubAccountRegistersSyncs(t *testing.T) {
	db, router := setupSubAccountTest(t)
	provider := createSubAccountActor(t, db, "freeze-provider", common.RoleChannelSupplierUser, 0)
	sub := createSubAccountActor(t, db, "freeze-sub", common.RoleSupplierSubAccountUser, provider.user.Id)
	active := channelPushSeedSite(t, db, "freeze-active")
	disabled := channelPushSeedSite(t, db, "freeze-disabled")
	require.NoError(t, db.Model(disabled).Update("disabled_at", time.Now().Unix()).Error)
	commonSite := channelPushSeedSite(t, db, "freeze-common")
	require.NoError(t, db.Model(commonSite).Update("remote_user_role", model.ThirdPartySiteRoleCommon).Error)
	deleted := channelPushSeedSite(t, db, "freeze-deleted")
	require.NoError(t, db.Delete(deleted).Error)
	path := fmt.Sprintf("/api/sub_account/%d/manage", sub.user.Id)
	syncRows := func() []model.ChannelPushSubAccountSync {
		t.Helper()
		var rows []model.ChannelPushSubAccountSync
		require.NoError(t, db.Where("sub_account_user_id = ?", sub.user.Id).Order("site_id").Find(&rows).Error)
		return rows
	}
	frozenAt := func() int64 {
		t.Helper()
		var user model.User
		require.NoError(t, db.First(&user, sub.user.Id).Error)
		return user.ChannelsFrozenAt
	}
	selfFrozenAt := func() int64 {
		t.Helper()
		status, result := subAccountCall(t, router, sub, http.MethodGet, "/api/user/self", "", "")
		require.Equal(t, http.StatusOK, status)
		var self struct {
			ChannelsFrozenAt int64 `json:"channels_frozen_at"`
		}
		require.NoError(t, common.Unmarshal(result.Data, &self))
		return self.ChannelsFrozenAt
	}

	_, result := subAccountCall(t, router, provider, http.MethodPost, path, "", `{"action":"freeze"}`)
	require.True(t, result.Success, result.Message)
	frozen := frozenAt()
	require.Positive(t, frozen)
	var item model.SubAccountListItem
	require.NoError(t, common.Unmarshal(result.Data, &item))
	assert.Equal(t, frozen, item.ChannelsFrozenAt)
	assert.Equal(t, frozen, selfFrozenAt())
	rows := syncRows()
	require.Len(t, rows, 3)
	for i, site := range []*model.ThirdPartySite{active, disabled, commonSite} {
		assert.Equal(t, site.Id, rows[i].SiteId)
		assert.Equal(t, frozen, rows[i].NextAttemptAt)
		assert.Zero(t, rows[i].Attempts)
	}
	assert.EqualValues(t, 1, countSubAccountAudits(t, db, "supplier.sub_account.freeze"))
	var audit model.AuditLog
	require.NoError(t, db.Where("action = ?", "supplier.sub_account.freeze").First(&audit).Error)
	require.NotNil(t, audit.Other.Op)
	params, err := common.Marshal(audit.Other.Op.Params)
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"username":"freeze-sub","id":%d,"target_user_id":%d}`, sub.user.Id, sub.user.Id), string(params))

	// A synchronization has since run on every site and failed.
	require.NoError(t, db.Model(&model.ChannelPushSubAccountSync{}).Where("sub_account_user_id = ?", sub.user.Id).
		Updates(map[string]any{"next_attempt_at": 0, "attempts": 2, "last_run_id": 77}).Error)
	settled := syncRows()
	audits := countSubAccountAudits(t, db, "")
	_, result = subAccountCall(t, router, provider, http.MethodPost, path, "", `{"action":"freeze"}`)
	require.True(t, result.Success, result.Message)
	assert.Equal(t, settled, syncRows())
	assert.Equal(t, frozen, frozenAt())
	assert.Equal(t, audits, countSubAccountAudits(t, db, ""), "repeating a freeze leaves no audit")

	before := time.Now().Unix()
	_, result = subAccountCall(t, router, provider, http.MethodPost, path, "", `{"action":"unfreeze"}`)
	require.True(t, result.Success, result.Message)
	after := time.Now().Unix()
	assert.Zero(t, frozenAt())
	assert.Zero(t, selfFrozenAt())
	rows = syncRows()
	require.Len(t, rows, 3)
	for _, row := range rows {
		assert.GreaterOrEqual(t, row.NextAttemptAt, before)
		assert.LessOrEqual(t, row.NextAttemptAt, after)
		assert.Equal(t, row.NextAttemptAt, row.UpdatedAt)
		assert.Zero(t, row.Attempts)
		assert.Equal(t, 77, row.LastRunId)
	}
	assert.EqualValues(t, 1, countSubAccountAudits(t, db, "supplier.sub_account.unfreeze"))
}

// TestSubAccountListSyncState: the list shows each sub-account's channel count,
// platform mark and synchronization state, which reads its registrations on
// usable sites only.
func TestSubAccountListSyncState(t *testing.T) {
	db, router := setupSubAccountTest(t)
	provider := createSubAccountActor(t, db, "state-provider", common.RoleChannelSupplierUser, 0)
	active := channelPushSeedSite(t, db, "state-active")
	disabled := channelPushSeedSite(t, db, "state-disabled")
	require.NoError(t, db.Model(disabled).Update("disabled_at", time.Now().Unix()).Error)
	run := func(status string) int {
		t.Helper()
		run := &model.ChannelPushRun{SiteId: active.Id, SiteName: active.Name, Status: status, StartedAt: time.Now().Unix()}
		require.NoError(t, db.Create(run).Error)
		return run.Id
	}
	now := time.Now().Unix()
	want := map[int]string{}
	subAccounts := map[string]*model.User{}
	for _, test := range []struct {
		username string
		syncs    []model.ChannelPushSubAccountSync
		state    string
	}{
		{"state-pending", []model.ChannelPushSubAccountSync{{SiteId: active.Id, NextAttemptAt: now}}, model.ChannelPushSubAccountSyncSyncing},
		{"state-running", []model.ChannelPushSubAccountSync{{SiteId: active.Id, LastRunId: run(model.ChannelPushRunRunning)}}, model.ChannelPushSubAccountSyncSyncing},
		{"state-retrying", []model.ChannelPushSubAccountSync{{SiteId: active.Id, NextAttemptAt: now, Attempts: 2}}, model.ChannelPushSubAccountSyncFailed},
		{"state-run-failed", []model.ChannelPushSubAccountSync{{SiteId: active.Id, LastRunId: run(model.ChannelPushRunPartial)}}, model.ChannelPushSubAccountSyncFailed},
		{"state-synced", []model.ChannelPushSubAccountSync{
			{SiteId: active.Id, LastRunId: run(model.ChannelPushRunSuccess)},
			{SiteId: disabled.Id, NextAttemptAt: now, Attempts: 3},
		}, model.ChannelPushSubAccountSyncSynced},
		{"state-untouched", nil, model.ChannelPushSubAccountSyncSynced},
	} {
		sub := &model.User{Username: test.username, DisplayName: test.username + "-name", Password: "unused-password", Role: common.RoleSupplierSubAccountUser,
			Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: test.username, ParentUserId: provider.user.Id}
		require.NoError(t, db.Create(sub).Error)
		for _, sync := range test.syncs {
			sync.SubAccountUserId = sub.Id
			require.NoError(t, db.Create(&sync).Error)
		}
		want[sub.Id] = test.state
		subAccounts[test.username] = sub
	}
	channelPushSeedChannel(t, db, subAccounts["state-synced"], "state-synced-a", common.ChannelStatusEnabled, "gpt-4o", 1)
	channelPushSeedChannel(t, db, subAccounts["state-synced"], "state-synced-b", common.ChannelStatusManuallyDisabled, "gpt-4o", 1)
	channelPushSeedChannel(t, db, provider.user, "state-provider-own", common.ChannelStatusEnabled, "gpt-4o", 1)
	require.NoError(t, db.Model(subAccounts["state-untouched"]).Updates(map[string]any{"status": common.UserStatusDisabled, "platform_disabled_at": now}).Error)

	_, result := subAccountCall(t, router, provider, http.MethodGet, "/api/sub_account/?p=1&page_size=20", "", "")
	require.True(t, result.Success, result.Message)
	var page struct {
		Total int                        `json:"total"`
		Items []model.SubAccountListItem `json:"items"`
	}
	require.NoError(t, common.Unmarshal(result.Data, &page))
	assert.Equal(t, len(want), page.Total)
	require.Len(t, page.Items, len(want))
	for i, item := range page.Items {
		if i > 0 {
			assert.Less(t, item.Id, page.Items[i-1].Id, "newest first")
		}
		assert.Equal(t, want[item.Id], item.SyncState, item.Username)
		wantChannels := int64(0)
		if item.Username == "state-synced" {
			wantChannels = 2
		}
		assert.Equal(t, wantChannels, item.ChannelCount, item.Username)
		assert.Equal(t, item.Username == "state-untouched", item.PlatformDisabled, item.Username)
	}

	for keyword, username := range map[string]string{"retry": "state-retrying", "untouched-na": "state-untouched"} {
		_, result = subAccountCall(t, router, provider, http.MethodGet, "/api/sub_account/?p=1&page_size=20&keyword="+keyword, "", "")
		require.True(t, result.Success, result.Message)
		require.NoError(t, common.Unmarshal(result.Data, &page))
		assert.Equal(t, 1, page.Total, keyword)
		require.Len(t, page.Items, 1, keyword)
		assert.Equal(t, username, page.Items[0].Username, keyword)
	}
}

// TestSubAccountVerificationScopes: only a channel supplier obtains a proof for
// sub-account management, never through an access token, and a manage proof
// binds a disable or an enable of one user only.
func TestSubAccountVerificationScopes(t *testing.T) {
	db, _ := setupSubAccountTest(t)
	actor := createSubAccountActor(t, db, "scope-user", common.RoleCommonUser, 0)
	scopes := []string{service.VerificationScopeSubAccountCreate, service.VerificationScopeSubAccountUpdate, service.VerificationScopeSubAccountManage}
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser, common.RoleChannelSupplierUser} {
		require.NoError(t, db.Model(actor.user).Update("role", role).Error)
		for _, scope := range scopes {
			requirements, err := service.GetVerificationRequirements(actor.identity, scope)
			if role != common.RoleChannelSupplierUser {
				assert.ErrorIs(t, err, service.ErrVerificationForbidden, "role %d scope %s", role, scope)
				continue
			}
			require.NoError(t, err, scope)
			assert.Equal(t, []service.VerificationMethodOption{{Method: service.VerificationMethodPassword, Available: true}}, requirements.Methods, scope)
		}
	}
	common.PasswordLoginEnabled = false
	for _, scope := range scopes {
		requirements, err := service.GetVerificationRequirements(actor.identity, scope)
		require.NoError(t, err, scope)
		assert.Equal(t, []service.VerificationMethodOption{{Method: service.VerificationMethodPassword, Reason: "Password authentication is disabled."}}, requirements.Methods, scope)
	}
	common.PasswordLoginEnabled = true

	_, token := createScopedAccessToken(t, actor.user.Id, 0, "user:write")
	tokenIdentity := service.AuthIdentity{UserID: actor.user.Id, SessionID: model.AccessTokenSessionID(token.Id), UserAuthVersion: actor.identity.UserAuthVersion, SessionVersion: 1}
	for _, scope := range scopes {
		_, err := service.GetVerificationRequirements(tokenIdentity, scope)
		assert.ErrorIs(t, err, service.ErrVerificationForbidden, scope)
	}

	for _, test := range []struct {
		name, scope, context string
		err                  error
	}{
		{"create", service.VerificationScopeSubAccountCreate, ``, nil},
		{"create with a target", service.VerificationScopeSubAccountCreate, `{"user_id":7}`, service.ErrVerificationContextInvalid},
		{"update", service.VerificationScopeSubAccountUpdate, `{"user_id":7}`, nil},
		{"update without a target", service.VerificationScopeSubAccountUpdate, `{}`, service.ErrVerificationContextInvalid},
		{"update extra field", service.VerificationScopeSubAccountUpdate, `{"user_id":7,"password":"x"}`, service.ErrVerificationContextInvalid},
		{"manage disable", service.VerificationScopeSubAccountManage, `{"user_id":7,"action":"disable"}`, nil},
		{"manage enable", service.VerificationScopeSubAccountManage, `{"user_id":7,"action":"enable"}`, nil},
		{"manage freeze", service.VerificationScopeSubAccountManage, `{"user_id":7,"action":"freeze"}`, service.ErrVerificationContextInvalid},
		{"manage extra field", service.VerificationScopeSubAccountManage, `{"user_id":7,"action":"disable","extra":true}`, service.ErrVerificationContextInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.BindVerificationOperation(service.VerificationOperation{Scope: test.scope, Context: []byte(test.context)})
			assert.ErrorIs(t, err, test.err)
		})
	}
}
