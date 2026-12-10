package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAuthLogoutRejectsRefreshCookieSessionMismatch(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "auth-logout-mismatch-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "logout-mismatch-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	sessionA, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-a")
	require.NoError(t, err)
	sessionB, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-b")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	c.Request.Header.Set("Authorization", "Bearer "+sessionA.AccessToken)
	c.Request.Header.Set("X-Auth-Session", sessionA.Session.SID)
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: sessionB.RefreshToken})

	AuthLogout(c)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, "AUTH_SESSION_MISMATCH", response.Code)
	for _, sid := range []string{sessionA.Session.SID, sessionB.Session.SID} {
		stored, err := model.GetUserSessionBySID(sid)
		require.NoError(t, err)
		assert.Equal(t, model.UserSessionStatusActive, stored.Status)
	}
}

func TestWriteAuthSessionErrorMapsSessionGrowthLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "active session limit",
			err:            model.ErrUserSessionLimit,
			expectedStatus: http.StatusConflict,
			expectedCode:   "AUTH_SESSION_LIMIT",
		},
		{
			name:           "issuance limit",
			err:            model.ErrUserSessionIssuanceLimit,
			expectedStatus: http.StatusTooManyRequests,
			expectedCode:   "AUTH_SESSION_ISSUANCE_LIMIT",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			writeAuthSessionError(c, test.err)

			assert.Equal(t, test.expectedStatus, recorder.Code)
			var response struct {
				Success bool   `json:"success"`
				Code    string `json:"code"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.False(t, response.Success)
			assert.Equal(t, test.expectedCode, response.Code)
		})
	}
}

func TestSessionLimitDoesNotRecordRejectedLoginAsSuccessful(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousActiveLimit := common.UserSessionActiveLimit
	previousIssuanceLimit := common.UserSessionIssuanceLimit
	previousIssuanceWindow := common.UserSessionIssuanceWindowSeconds
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	model.DB = db
	common.RedisEnabled = false
	common.UserSessionActiveLimit = 1
	common.UserSessionIssuanceLimit = 100
	common.UserSessionIssuanceWindowSeconds = int64(common.DefaultUserSessionIssuanceWindowSeconds)
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.UserSessionActiveLimit = previousActiveLimit
		common.UserSessionIssuanceLimit = previousIssuanceLimit
		common.UserSessionIssuanceWindowSeconds = previousIssuanceWindow
	})

	const previousLastLoginAt = int64(123)
	user := &model.User{
		Username: "rejected-login-audit-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, LastLoginAt: previousLastLoginAt,
	}
	require.NoError(t, db.Create(user).Error)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.UserSession{
		SID: "existing-active-session", UserID: user.Id, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "hash", LoginMethod: "password",
		CreatedAt: now, LastActiveAt: now, ExpiresAt: now + 3600,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", nil)
	setupLogin(user, nil, c)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, previousLastLoginAt, stored.LastLoginAt)
}

const subAccountTestPassword = "sub-account-password"

// setupSubAccountAuthSessionTest creates an enabled channel supplier and a
// provider sub-account under it, both signing in with subAccountTestPassword.
func setupSubAccountAuthSessionTest(t *testing.T) (*model.User, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousSecret := common.RedisEnabled, common.SessionSecret
	previousPasswordLogin, previousEncryption := common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}, &model.AuditLog{}))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.SessionSecret = false, "sub-account-auth-session-test-secret"
	common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled, common.SessionSecret = previousRedis, previousSecret
		common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = previousPasswordLogin, previousEncryption
		if connection, err := db.DB(); err == nil {
			_ = connection.Close()
		}
	})
	password, err := common.Password2Hash(subAccountTestPassword)
	require.NoError(t, err)
	parent := &model.User{Username: "auth-parent", Password: password, Role: common.RoleChannelSupplierUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "auth-parent"}
	require.NoError(t, db.Create(parent).Error)
	sub := &model.User{Username: "auth-sub", Password: password, Role: common.RoleSupplierSubAccountUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "auth-sub", ParentUserId: parent.Id}
	require.NoError(t, db.Create(sub).Error)
	return parent, sub
}

// TestSubAccountSignInFollowsParent: a provider sub-account signs in with its
// password only while its parent is available. Otherwise the sign-in fails
// after the password check, names the parent as the cause and issues no
// session.
func TestSubAccountSignInFollowsParent(t *testing.T) {
	parent, sub := setupSubAccountAuthSessionTest(t)
	router := gin.New()
	router.POST("/api/user/login", Login)
	signIn := func() (bool, string, string) {
		request := httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(`{"username":"auth-sub","password":"`+subAccountTestPassword+`"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code)
		var body struct {
			Success    bool   `json:"success"`
			Message    string `json:"message"`
			MessageKey string `json:"message_key"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		return body.Success, body.Message, body.MessageKey
	}
	countSessions := func() int64 {
		var count int64
		require.NoError(t, model.DB.Model(&model.UserSession{}).Where("user_id = ?", sub.Id).Count(&count).Error)
		return count
	}

	success, message, _ := signIn()
	require.True(t, success, message)
	sessions := countSessions()
	require.EqualValues(t, 1, sessions)

	require.NoError(t, model.DB.Model(parent).Update("status", common.UserStatusDisabled).Error)
	success, message, messageKey := signIn()
	assert.False(t, success)
	assert.Equal(t, "The parent provider account is unavailable, so this sub-account cannot sign in", message)
	assert.Equal(t, message, messageKey, "the web console translates the message key")
	assert.Equal(t, sessions, countSessions())
}

// TestSubAccountRefreshFollowsParent: refreshing a provider sub-account's
// session fails while its parent is disabled, without revoking or rotating the
// session, so the same refresh token works again once the parent is restored.
func TestSubAccountRefreshFollowsParent(t *testing.T) {
	parent, sub := setupSubAccountAuthSessionTest(t)
	bundle, err := service.CreateLoginSession(sub.Id, "password", "127.0.0.1", "sub-account-refresh-test")
	require.NoError(t, err)
	issued, err := model.GetUserSessionBySID(bundle.Session.SID)
	require.NoError(t, err)
	refresh := func() (int, bool, string) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
		c.Request.Header.Set("X-Auth-Session", bundle.Session.SID)
		c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: bundle.RefreshToken})
		RefreshAuth(c)
		var body struct {
			Success bool   `json:"success"`
			Code    string `json:"code"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		return recorder.Code, body.Success, body.Code
	}

	require.NoError(t, model.DB.Model(parent).Update("status", common.UserStatusDisabled).Error)
	status, success, code := refresh()
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.False(t, success)
	assert.Equal(t, "AUTH_SESSION_REVOKED", code)
	stored, err := model.GetUserSessionBySID(bundle.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusActive, stored.Status, "the parent's state never revokes the session")
	assert.Equal(t, issued.RefreshHash, stored.RefreshHash, "a refused refresh does not rotate the session")

	require.NoError(t, model.DB.Model(parent).Update("status", common.UserStatusEnabled).Error)
	status, success, _ = refresh()
	assert.Equal(t, http.StatusOK, status)
	assert.True(t, success)
}
