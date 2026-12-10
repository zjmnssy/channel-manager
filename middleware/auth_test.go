package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDashboardAuthMiddlewareTest(t *testing.T) {
	t.Helper()
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.AuditLog{}, &model.UserAccessToken{}, &model.Option{}))
	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "middleware-auth-test-secret"
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})
}

func issueExpiredDashboardAccessToken(t *testing.T, identity service.AuthIdentity) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss":       "new-api",
		"aud":       []string{"new-api-dashboard"},
		"sub":       fmt.Sprintf("%d", identity.UserID),
		"token_use": "access",
		"sid":       identity.SessionID,
		"uv":        identity.UserAuthVersion,
		"sv":        identity.SessionVersion,
		"exp":       time.Now().Add(-time.Minute).Unix(),
		"nbf":       time.Now().Add(-2 * time.Minute).Unix(),
		"iat":       time.Now().Add(-2 * time.Minute).Unix(),
	}
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	_, err := mac.Write([]byte("new-api/auth/access/v1"))
	require.NoError(t, err)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(mac.Sum(nil))
	require.NoError(t, err)
	return token
}

func tamperDashboardToken(token string) string {
	tamperAt := len(token) - 2
	replacement := "x"
	if token[tamperAt] == 'x' {
		replacement = "y"
	}
	return token[:tamperAt] + replacement + token[tamperAt+1:]
}

func createMiddlewarePATUser(t *testing.T, username, token string) *model.User {
	t.Helper()
	user := &model.User{
		Username: username, Password: "password-placeholder", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AccessToken: &token, AuthVersion: 1,
		AffCode: "middleware-aff-" + username,
	}
	require.NoError(t, model.DB.Create(user).Error)
	return user
}

// Read-only API key routes (/api/usage/token, /api/log/token) are called by
// scripts, not the web console, so their errors are translated by the backend
// in the language the request asks for.
func TestTokenAuthReadOnlyTranslatesErrors(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		acceptLanguage string
		want           string
	}{
		{"zh-CN", "未提供令牌"},
		{"en-US", "Token not provided"},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/log/token", nil)
		c.Request.Header.Set("Accept-Language", tc.acceptLanguage)
		TokenAuthReadOnly()(c)
		assert.True(t, c.IsAborted(), tc.acceptLanguage)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code, tc.acceptLanguage)
		assert.JSONEq(t, `{"success":false,"message":"`+tc.want+`"}`, recorder.Body.String(), tc.acceptLanguage)
	}
}

func TestUserAuthAllowsOpaqueDottedPAT(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	user := createMiddlewarePATUser(t, "dotted-pat-user", "opaque.key.with-dots")
	router := gin.New()
	router.GET("/protected", UserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")})
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer opaque.key.with-dots")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusOK, response.Code)
	var body struct {
		ID int `json:"id"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, user.Id, body.ID)
}

func TestUserAuthNeverFallsBackForRecognizedInvalidInternalJWT(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	identity := service.AuthIdentity{UserID: 42, SessionID: "session-42", UserAuthVersion: 1, SessionVersion: 1}
	token, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	tampered := tamperDashboardToken(token)
	createMiddlewarePATUser(t, "jwt-fallback-user", tampered)
	router := gin.New()
	router.GET("/protected", UserAuth(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+tampered)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), "AUTH_UNAUTHORIZED")
}

func TestDashboardAuthRejectsRedisRoleTampering(t *testing.T) {
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		t.Run(fmt.Sprintf("role_%d", role), func(t *testing.T) {
			setupDashboardAuthMiddlewareTest(t)
			gin.SetMode(gin.TestMode)
			_, redisClient := useRateLimitMiniRedis(t)
			legacy := "cache-integrity-legacy"
			user := createMiddlewarePATUser(t, "cache-integrity", legacy)
			require.NoError(t, model.DB.Model(user).Update("role", role).Error)
			bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "cache-integrity-test")
			require.NoError(t, err)
			pat, _ := createMiddlewareScopedToken(t, user.Id, 0, "profile:read", "user:read")

			router := gin.New()
			router.GET("/api/perf-metrics", RootAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			router.GET("/api/user/", AdminAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			showIdentity := func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id"), "role": c.GetInt("role")})
			}
			router.GET("/api/user/self", UserAuth(), showIdentity)
			router.GET("/api/pricing", TryUserAuth(), showIdentity)
			rootStatus, adminStatus := http.StatusForbidden, http.StatusForbidden
			if role == common.RoleRootUser {
				rootStatus = http.StatusNoContent
			}
			if role >= common.RoleAdminUser {
				adminStatus = http.StatusNoContent
			}
			for _, credential := range []struct{ name, raw string }{
				{name: "login JWT", raw: bundle.AccessToken},
				{name: "scoped PAT", raw: pat},
				{name: "legacy token", raw: legacy},
			} {
				t.Run(credential.name, func(t *testing.T) {
					cacheKey := fmt.Sprintf("user:%d", user.Id)
					require.NoError(t, redisClient.HSet(t.Context(), cacheKey, "Role", role).Err())
					response := middlewareBearerRequest(router, "/api/perf-metrics", credential.raw)
					require.Equal(t, rootStatus, response.Code, response.Body.String())
					response = middlewareBearerRequest(router, "/api/user/", credential.raw)
					require.Equal(t, adminStatus, response.Code, response.Body.String())

					require.NoError(t, redisClient.HSet(t.Context(), cacheKey, "Role", common.RoleRootUser).Err())
					response = middlewareBearerRequest(router, "/api/perf-metrics", credential.raw)
					assert.Equal(t, rootStatus, response.Code, response.Body.String())
					response = middlewareBearerRequest(router, "/api/user/", credential.raw)
					assert.Equal(t, adminStatus, response.Code, response.Body.String())
					for _, path := range []string{"/api/user/self", "/api/pricing"} {
						response = middlewareBearerRequest(router, path, credential.raw)
						require.Equal(t, http.StatusOK, response.Code, response.Body.String())
						var body struct {
							ID   int `json:"id"`
							Role int `json:"role"`
						}
						require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
						assert.Equal(t, user.Id, body.ID, path)
						assert.Equal(t, role, body.Role, path)
					}
				})
			}
			stored, err := model.GetUserById(user.Id, false)
			require.NoError(t, err)
			assert.Equal(t, role, stored.Role)
			if role == common.RoleCommonUser {
				const callbackName = "test:dashboard-auth-user-read-failure"
				require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						tx.AddError(errors.New("forced user database read failure"))
					}
				}))
				t.Cleanup(func() { model.DB.Callback().Query().Remove(callbackName) })
				response := middlewareBearerRequest(router, "/api/user/self", bundle.AccessToken)
				assert.Equal(t, http.StatusOK, response.Code, "a valid cache hit must not query the user table")
				require.NoError(t, redisClient.HSet(t.Context(), fmt.Sprintf("user:%d", user.Id), "CacheMAC", "tampered", "Role", common.RoleRootUser).Err())
				response = middlewareBearerRequest(router, "/api/perf-metrics", bundle.AccessToken)
				assert.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
				assert.Contains(t, response.Body.String(), "AUTH_INTERNAL_ERROR")
			}
		})
	}
}

func TestTryUserAuthCredentialClassification(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)

	patUser := createMiddlewarePATUser(t, "optional-pat-user", "optional.pat.with-dots")
	internalUser := createMiddlewarePATUser(t, "optional-session-user", "unrelated-pat")
	scopedPAT, _ := createMiddlewareScopedToken(t, patUser.Id, 0, "profile:read")
	now := time.Now().Unix()
	session := &model.UserSession{
		SID:             "optional-auth-session",
		UserID:          internalUser.Id,
		Version:         1,
		UserAuthVersion: internalUser.AuthVersion,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     "refresh-hash",
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}
	require.NoError(t, model.CreateUserSession(session))
	identity := service.AuthIdentity{
		UserID:          internalUser.Id,
		SessionID:       session.SID,
		UserAuthVersion: session.UserAuthVersion,
		SessionVersion:  session.Version,
	}
	accessToken, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	require.NoError(t, model.DB.AutoMigrate(&model.AuthFlow{}))
	binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: "channel.key.read", Context: []byte(`{"channel_id":123}`)})
	require.NoError(t, err)
	securityProof, _, err := service.IssueSecurityProof(identity, "2fa", binding)
	require.NoError(t, err)
	externalToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "external-issuer",
		"aud": "external-audience",
		"exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString([]byte("external-secret"))
	require.NoError(t, err)

	router := gin.New()
	router.GET("/optional", TryUserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"id":               c.GetInt("id"),
			"use_access_token": c.GetBool("use_access_token"),
		})
	})

	tests := []struct {
		name          string
		token         string
		wantStatus    int
		wantUserID    int
		wantPAT       bool
		wantErrorCode string
	}{
		{name: "no authorization header", wantStatus: http.StatusOK},
		{name: "opaque unmatched credential", token: "opaque-relay-key", wantStatus: http.StatusOK},
		{name: "dotted unmatched credential", token: "ordinary.key.with-dots", wantStatus: http.StatusOK},
		{name: "third party jwt", token: externalToken, wantStatus: http.StatusOK},
		{name: "valid pat", token: "optional.pat.with-dots", wantStatus: http.StatusOK, wantUserID: patUser.Id, wantPAT: true},
		{name: "scoped pat outside its grant stays anonymous", token: scopedPAT, wantStatus: http.StatusOK},
		{name: "valid internal access jwt", token: accessToken, wantStatus: http.StatusOK, wantUserID: internalUser.Id},
		{name: "expired internal access jwt", token: issueExpiredDashboardAccessToken(t, identity), wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_TOKEN_EXPIRED"},
		{name: "tampered internal access jwt", token: tamperDashboardToken(accessToken), wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_UNAUTHORIZED"},
		{name: "security proof used as access", token: securityProof, wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_UNAUTHORIZED"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/optional", nil)
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			assert.Equal(t, test.wantStatus, response.Code)
			if test.wantErrorCode != "" {
				assert.Contains(t, response.Body.String(), test.wantErrorCode)
				return
			}
			var body struct {
				ID             int  `json:"id"`
				UseAccessToken bool `json:"use_access_token"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.Equal(t, test.wantUserID, body.ID)
			assert.Equal(t, test.wantPAT, body.UseAccessToken)
		})
	}

	requiredRouter := gin.New()
	requiredRouter.GET("/required", UserAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	requiredRequest := httptest.NewRequest(http.MethodGet, "/required", nil)
	requiredRequest.Header.Set("Authorization", "Bearer ordinary-unmatched-key")
	requiredResponse := httptest.NewRecorder()
	requiredRouter.ServeHTTP(requiredResponse, requiredRequest)
	assert.Equal(t, http.StatusUnauthorized, requiredResponse.Code, "required dashboard authentication must not adopt optional-auth fallback semantics")

	var patUserQueries int
	forcedCacheError := errors.New("forced PAT user cache lookup failure")
	const callbackName = "test:optional-auth-pat-user-cache-failure"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != "users" {
			return
		}
		patUserQueries++
		if patUserQueries == 2 {
			tx.AddError(forcedCacheError)
		}
	}))
	cacheFailureRequest := httptest.NewRequest(http.MethodGet, "/optional", nil)
	cacheFailureRequest.Header.Set("Authorization", "Bearer optional.pat.with-dots")
	cacheFailureResponse := httptest.NewRecorder()
	router.ServeHTTP(cacheFailureResponse, cacheFailureRequest)
	model.DB.Callback().Query().Remove(callbackName)
	assert.Equal(t, http.StatusInternalServerError, cacheFailureResponse.Code)
	assert.Contains(t, cacheFailureResponse.Body.String(), "AUTH_INTERNAL_ERROR")

	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	databaseFailureRequest := httptest.NewRequest(http.MethodGet, "/optional", nil)
	databaseFailureRequest.Header.Set("Authorization", "Bearer database-failure-key")
	databaseFailureResponse := httptest.NewRecorder()
	router.ServeHTTP(databaseFailureResponse, databaseFailureRequest)
	assert.Equal(t, http.StatusInternalServerError, databaseFailureResponse.Code)
	assert.Contains(t, databaseFailureResponse.Body.String(), "AUTH_INTERNAL_ERROR")
}

func createMiddlewareScopedToken(t *testing.T, userID int, expiresAt int64, scopes ...string) (string, *model.UserAccessToken) {
	t.Helper()
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := &model.UserAccessToken{Name: "middleware token", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw), ExpiresAt: expiresAt}
	require.NoError(t, token.SetScopes(scopes))
	require.NoError(t, model.CreateUserAccessToken(userID, token, service.AccessTokenMaxPerUser))
	return raw, token
}

func middlewareBearerRequest(router *gin.Engine, path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestUserAuthAppliesAccessTokenRouteRules(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster })
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(model.DB))
	// The channel router declares this rule when it registers the route.
	DeclareAccessTokenPermissionRoute(http.MethodGet, "/api/channel/", authz.ChannelRead)

	legacy := "middleware-legacy-token"
	admin := createMiddlewarePATUser(t, "route-rule-admin", legacy)
	require.NoError(t, model.DB.Model(admin).Update("role", common.RoleAdminUser).Error)
	profile, _ := createMiddlewareScopedToken(t, admin.Id, 0, "profile:read")
	channel, _ := createMiddlewareScopedToken(t, admin.Id, time.Now().Unix()+3600, "channel:read")
	expired, _ := createMiddlewareScopedToken(t, admin.Id, time.Now().Unix()-1, "profile:read")

	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")}) }
	router := gin.New()
	router.GET("/api/user/self", UserAuth(), ok)
	router.GET("/api/user/access_tokens", UserAuth(), ok)
	router.GET("/api/undeclared", UserAuth(), ok)
	router.GET("/api/channel/", AdminAuth(), RequirePermission(authz.ChannelRead), ok)
	router.GET("/api/pricing", TryUserAuth(), ok)

	for _, test := range []struct {
		name, path, token, code, reason string
		status                          int
	}{
		{name: "granted scope on a never expiring token", path: "/api/user/self", token: profile, status: http.StatusOK},
		{name: "missing scope", path: "/api/user/self", token: channel, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "undeclared route", path: "/api/undeclared", token: profile, status: http.StatusForbidden, code: "ACCESS_TOKEN_ROUTE_UNDECLARED", reason: "route_undeclared"},
		{name: "session route", path: "/api/user/access_tokens", token: profile, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "permission route with its scope", path: "/api/channel/", token: channel, status: http.StatusOK},
		{name: "permission route without its scope", path: "/api/channel/", token: profile, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "expired token", path: "/api/user/self", token: expired, status: http.StatusUnauthorized, code: "ACCESS_TOKEN_EXPIRED", reason: "expired"},
		{name: "legacy token before the deadline", path: "/api/user/self", token: legacy, status: http.StatusOK},
		{name: "legacy token on a session route", path: "/api/user/access_tokens", token: legacy, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := middlewareBearerRequest(router, test.path, test.token)
			assert.Equal(t, test.status, response.Code, response.Body.String())
			if test.code != "" {
				assert.Contains(t, response.Body.String(), `"code":"`+test.code+`"`)
			}
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.Where("category = ?", model.AuditCategoryAccessToken).Order("id desc").First(&audit).Error)
			assert.Equal(t, model.AccessTokenFingerprint(test.token), audit.TokenRef)
			assert.Equal(t, test.status, audit.Status)
			if test.reason == "" {
				return
			}
			require.NotNil(t, audit.Other.Op)
			params, err := common.Marshal(audit.Other.Op.Params)
			require.NoError(t, err)
			assert.Contains(t, string(params), `"failure_reason":"`+test.reason+`"`)
			if test.code == "ACCESS_TOKEN_SCOPE_DENIED" {
				assert.Contains(t, string(params), `"required_scope":"`)
			}
		})
	}

	// The token grant never widens the account: revoking the Casbin permission
	// rejects a token that still carries the scope.
	require.NoError(t, authz.SetUserPermissions(admin.Id, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionRead: false}}))
	response := middlewareBearerRequest(router, "/api/channel/", channel)
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.NotContains(t, response.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")

	require.NoError(t, model.DB.Model(admin).Update("status", common.UserStatusDisabled).Error)
	response = middlewareBearerRequest(router, "/api/user/self", profile)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), `"code":"AUTH_USER_DISABLED"`)
	require.NoError(t, model.DB.Model(admin).Update("status", common.UserStatusEnabled).Error)
	assert.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/user/self", profile).Code, "disabling a user keeps the token")

	require.NoError(t, model.DB.Model(&model.Option{}).Where(&model.Option{Key: "LegacyAccessTokenRetireAt"}).Update("value", fmt.Sprint(time.Now().Unix()-1)).Error)
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	response = middlewareBearerRequest(router, "/api/user/self", legacy)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), `"code":"ACCESS_TOKEN_LEGACY_RETIRED"`)
	response = middlewareBearerRequest(router, "/api/pricing", legacy)
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":0}`, response.Body.String(), "optional authentication treats a retired token as anonymous")
	assert.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/user/self", profile).Code, "the deadline only retires legacy tokens")
}

func TestAccessTokenIdentityAndSingleLookup(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	legacy := "middleware-identity-legacy"
	user := createMiddlewarePATUser(t, "identity-user", legacy)
	scoped, token := createMiddlewareScopedToken(t, user.Id, 0, "profile:read")

	router := gin.New()
	router.Use(AccessTokenAudit())
	router.GET("/api/user/self", UserAuth(), func(c *gin.Context) {
		_, session := GetSessionAuthIdentity(c)
		identity, stepUp := GetStepUpIdentity(c)
		c.JSON(http.StatusOK, gin.H{"session": session, "step_up": stepUp, "identity": identity})
	})

	var queries []string
	const callbackName = "test:access-token-lookup-count"
	require.NoError(t, model.DB.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.Table+" "+tx.Statement.SQL.String())
	}))
	t.Cleanup(func() { model.DB.Callback().Query().Remove(callbackName) })
	countQueries := func(table, fragment string) int {
		count := 0
		for _, query := range queries {
			if strings.HasPrefix(query, table+" ") && strings.Contains(query, fragment) {
				count++
			}
		}
		return count
	}

	for _, test := range []struct {
		name, token string
		stepUp      bool
		tokenTable  int
		legacyQuery int
	}{
		{name: "scoped token", token: scoped, stepUp: true, tokenTable: 1},
		{name: "legacy token", token: legacy, legacyQuery: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			queries = nil
			response := middlewareBearerRequest(router, "/api/user/self", test.token)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var body struct {
				Session  bool                 `json:"session"`
				StepUp   bool                 `json:"step_up"`
				Identity service.AuthIdentity `json:"identity"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.False(t, body.Session, "an access token is never a browser session")
			assert.Equal(t, test.stepUp, body.StepUp)
			if test.stepUp {
				assert.Equal(t, service.AuthIdentity{UserID: user.Id, SessionID: model.AccessTokenSessionID(token.Id), UserAuthVersion: user.AuthVersion, SessionVersion: model.AccessTokenSessionVersion}, body.Identity)
			}
			// The access audit and authentication share one lookup: the
			// credential query plus the owner's user row.
			assert.Len(t, queries, 2)
			assert.Equal(t, test.tokenTable, countQueries("user_access_tokens", "token_hash"))
			assert.Equal(t, test.legacyQuery, countQueries("users", "access_token = "))
		})
	}
}

func TestChannelSupplierAuth(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	// The channel router declares these rules when it registers the routes.
	DeclareAccessTokenPermissionRoute(http.MethodGet, "/api/channel/", authz.ChannelRead)
	DeclareAccessTokenPermissionRoute(http.MethodPost, "/api/channel/", authz.ChannelSensitiveWrite)
	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) }
	router := gin.New()
	router.GET("/api/channel/", ChannelSupplierAuth(), ok)
	router.POST("/api/channel/", ChannelSupplierAuth(), ok)
	request := func(method, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/channel/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	users := map[int]*model.User{}
	sessions := map[int]string{}
	legacyTokens := map[int]string{}
	// A sub-account is usable only under an enabled channel supplier, so the
	// supplier is created first and becomes its parent.
	for _, role := range []int{common.RoleCommonUser, common.RoleChannelSupplierUser, common.RoleSupplierSubAccountUser, common.RoleAdminUser} {
		legacyTokens[role] = fmt.Sprintf("channel-gate-legacy-%d", role)
		user := createMiddlewarePATUser(t, fmt.Sprintf("channel-gate-%d", role), legacyTokens[role])
		require.NoError(t, model.DB.Model(user).Update("role", role).Error)
		if role == common.RoleSupplierSubAccountUser {
			require.NoError(t, model.DB.Model(user).Update("parent_user_id", users[common.RoleChannelSupplierUser].Id).Error)
		}
		bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "channel-gate-test")
		require.NoError(t, err)
		users[role], sessions[role] = user, bundle.AccessToken
	}

	response := request(http.MethodGet, sessions[common.RoleCommonUser])
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"code":"AUTH_INSUFFICIENT_PRIVILEGE"`)

	// Lowering the gate below administrators must keep the write audit.
	for _, role := range []int{common.RoleSupplierSubAccountUser, common.RoleChannelSupplierUser, common.RoleAdminUser} {
		t.Run(fmt.Sprintf("session of role %d", role), func(t *testing.T) {
			response := request(http.MethodGet, sessions[role])
			assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
			response = request(http.MethodPost, sessions[role])
			assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var audits []model.AuditLog
			require.NoError(t, model.LOG_DB.Where("user_id = ? AND category = ?", users[role].Id, model.AuditCategoryOperation).Find(&audits).Error)
			require.Len(t, audits, 1, "the write is audited, the read is not")
			assert.Equal(t, role, audits[0].ActorRole)
			assert.Equal(t, http.MethodPost, audits[0].Method)
		})
	}

	// A demotion revokes sessions but not access tokens, so a supplier's or a
	// sub-account's token never passes the gate, even one carrying the channel
	// scope. The rejection comes before the route's scope rule, which still
	// binds the tokens of administrators.
	supplierID, subAccountID, adminID := users[common.RoleChannelSupplierUser].Id, users[common.RoleSupplierSubAccountUser].Id, users[common.RoleAdminUser].Id
	supplierChannelPAT, _ := createMiddlewareScopedToken(t, supplierID, 0, service.AccessTokenScopeOf(authz.ChannelRead))
	supplierProfilePAT, _ := createMiddlewareScopedToken(t, supplierID, 0, "profile:read")
	subAccountChannelPAT, _ := createMiddlewareScopedToken(t, subAccountID, 0, service.AccessTokenScopeOf(authz.ChannelRead))
	subAccountProfilePAT, _ := createMiddlewareScopedToken(t, subAccountID, 0, "profile:read")
	adminChannelPAT, _ := createMiddlewareScopedToken(t, adminID, 0, service.AccessTokenScopeOf(authz.ChannelRead))
	adminProfilePAT, _ := createMiddlewareScopedToken(t, adminID, 0, "profile:read")
	for _, test := range []struct {
		name, method, token, code, reason string
		status                            int
	}{
		{name: "supplier scoped PAT with the channel scope", method: http.MethodGet, token: supplierChannelPAT, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "supplier scoped PAT without the channel scope", method: http.MethodPost, token: supplierProfilePAT, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "supplier legacy token", method: http.MethodGet, token: legacyTokens[common.RoleChannelSupplierUser], status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "sub-account scoped PAT with the channel scope", method: http.MethodGet, token: subAccountChannelPAT, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "sub-account scoped PAT without the channel scope", method: http.MethodPost, token: subAccountProfilePAT, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "sub-account legacy token", method: http.MethodGet, token: legacyTokens[common.RoleSupplierSubAccountUser], status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "administrator scoped PAT with the channel scope", method: http.MethodGet, token: adminChannelPAT, status: http.StatusOK},
		{name: "administrator scoped PAT without the channel scope", method: http.MethodPost, token: adminProfilePAT, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "administrator legacy token", method: http.MethodGet, token: legacyTokens[common.RoleAdminUser], status: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := request(test.method, test.token)
			assert.Equal(t, test.status, response.Code, response.Body.String())
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.Where("category = ? AND token_ref = ?", model.AuditCategoryAccessToken, model.AccessTokenFingerprint(test.token)).Last(&audit).Error)
			assert.Equal(t, test.status, audit.Status)
			if test.code == "" {
				return
			}
			assert.Contains(t, response.Body.String(), `"code":"`+test.code+`"`)
			require.NotNil(t, audit.Other.Op)
			params, err := common.Marshal(audit.Other.Op.Params)
			require.NoError(t, err)
			assert.Contains(t, string(params), `"failure_reason":"`+test.reason+`"`)
		})
	}
}

// createMiddlewareSubAccount creates an enabled channel supplier and a
// provider sub-account under it.
func createMiddlewareSubAccount(t *testing.T, name string) (*model.User, *model.User) {
	t.Helper()
	parent := &model.User{Username: name + "-parent", Password: "password-placeholder", Role: common.RoleChannelSupplierUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: name + "-parent"}
	require.NoError(t, model.DB.Create(parent).Error)
	sub := &model.User{Username: name + "-sub", Password: "password-placeholder", Role: common.RoleSupplierSubAccountUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: name + "-sub", ParentUserId: parent.Id}
	require.NoError(t, model.DB.Create(sub).Error)
	return parent, sub
}

// TestSubAccountSessionFollowsParent: a provider sub-account's session works
// only while its parent is an enabled channel supplier. The session is
// refused, not revoked, so the same session works again once the parent is
// restored.
func TestSubAccountSessionFollowsParent(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	_, redisClient := useRateLimitMiniRedis(t)
	parent, sub := createMiddlewareSubAccount(t, "session")
	bundle, err := service.CreateLoginSession(sub.Id, "password", "127.0.0.1", "sub-account-session-test")
	require.NoError(t, err)
	router := gin.New()
	router.GET("/api/user/self", UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")}) })
	response := middlewareBearerRequest(router, "/api/user/self", bundle.AccessToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	// Each change is written to the row and the changed user's cache entry is
	// cleared, so the next request reads the row.
	setUserColumn := func(userID int, column string, value any) {
		require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Where("id = ?", userID).Update(column, value).Error)
		require.NoError(t, redisClient.Del(t.Context(), fmt.Sprintf("user:%d", userID)).Err())
	}
	for _, test := range []struct {
		name             string
		userID           int
		column           string
		broken, restored any
	}{
		{name: "parent disabled", userID: parent.Id, column: "status", broken: common.UserStatusDisabled, restored: common.UserStatusEnabled},
		{name: "parent soft deleted", userID: parent.Id, column: "deleted_at", broken: time.Now(), restored: nil},
		{name: "parent no longer a channel supplier", userID: parent.Id, column: "role", broken: common.RoleCommonUser, restored: common.RoleChannelSupplierUser},
		{name: "no parent", userID: sub.Id, column: "parent_user_id", broken: 0, restored: parent.Id},
	} {
		t.Run(test.name, func(t *testing.T) {
			setUserColumn(test.userID, test.column, test.broken)
			response := middlewareBearerRequest(router, "/api/user/self", bundle.AccessToken)
			assert.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
			assert.Contains(t, response.Body.String(), `"code":"AUTH_SESSION_REVOKED"`)

			setUserColumn(test.userID, test.column, test.restored)
			response = middlewareBearerRequest(router, "/api/user/self", bundle.AccessToken)
			assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
		})
	}
}

// TestSubAccountAccessTokenFollowsParent: while its parent is unavailable, a
// provider sub-account's access token is refused by required authentication
// and leaves optional authentication anonymous. The token is not revoked.
func TestSubAccountAccessTokenFollowsParent(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	parent, sub := createMiddlewareSubAccount(t, "token")
	token, _ := createMiddlewareScopedToken(t, sub.Id, 0, "profile:read")
	showID := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")}) }
	router := gin.New()
	router.GET("/api/user/self", UserAuth(), showID)
	router.GET("/api/pricing", TryUserAuth(), showID)

	for _, test := range []struct {
		name           string
		parentStatus   int
		requiredStatus int
		optionalID     int
	}{
		{name: "parent enabled", parentStatus: common.UserStatusEnabled, requiredStatus: http.StatusOK, optionalID: sub.Id},
		{name: "parent disabled", parentStatus: common.UserStatusDisabled, requiredStatus: http.StatusUnauthorized},
		{name: "parent restored", parentStatus: common.UserStatusEnabled, requiredStatus: http.StatusOK, optionalID: sub.Id},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, model.DB.Model(parent).Update("status", test.parentStatus).Error)
			response := middlewareBearerRequest(router, "/api/user/self", token)
			assert.Equal(t, test.requiredStatus, response.Code, response.Body.String())
			if test.requiredStatus == http.StatusUnauthorized {
				assert.Contains(t, response.Body.String(), `"code":"AUTH_SESSION_REVOKED"`)
			}

			response = middlewareBearerRequest(router, "/api/pricing", token)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var body struct {
				ID int `json:"id"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.Equal(t, test.optionalID, body.ID)
		})
	}
}

// TestTokenAuthRejectsSubAccountWithoutParent: while its parent is
// unavailable, a provider sub-account's API key is refused as the key of a
// banned user is.
func TestTokenAuthRejectsSubAccountWithoutParent(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	require.NoError(t, i18n.Init())
	// The key lookup quotes the reserved key column for the dialect, which
	// InitLogDB sets up when the log database is the main one.
	previousLog, previousMaster := common.LogDatabaseType(), common.IsMasterNode
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")
	t.Cleanup(func() {
		common.SetLogDatabaseType(previousLog)
		common.IsMasterNode = previousMaster
	})
	require.NoError(t, model.InitLogDB())
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	parent, sub := createMiddlewareSubAccount(t, "relay")
	const relayKey = "subaccountrelaykey"
	require.NoError(t, model.DB.Create(&model.Token{UserId: sub.Id, Key: relayKey, Name: "sub-account key", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)

	for _, test := range []struct {
		name         string
		auth         gin.HandlerFunc
		path         string
		parentStatus int
		banned       bool
	}{
		{name: "read-only with the parent enabled", auth: TokenAuthReadOnly(), path: "/api/usage/token", parentStatus: common.UserStatusEnabled},
		{name: "read-only with the parent disabled", auth: TokenAuthReadOnly(), path: "/api/usage/token", parentStatus: common.UserStatusDisabled, banned: true},
		{name: "relay with the parent enabled", auth: TokenAuth(), path: "/v1/chat/completions", parentStatus: common.UserStatusEnabled},
		{name: "relay with the parent disabled", auth: TokenAuth(), path: "/v1/chat/completions", parentStatus: common.UserStatusDisabled, banned: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, model.DB.Model(parent).Update("status", test.parentStatus).Error)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, test.path, nil)
			c.Request.Header.Set("Authorization", "Bearer sk-"+relayKey)
			c.Request.Header.Set("Accept-Language", "zh-CN")
			test.auth(c)
			assert.Equal(t, test.banned, c.IsAborted(), recorder.Body.String())
			if test.banned {
				assert.Equal(t, http.StatusForbidden, recorder.Code)
				assert.Contains(t, recorder.Body.String(), "用户已被封禁")
			}
		})
	}
}

// TestPlatformFinanceAuthGate drives the gates with sessions of every role and
// with access tokens: a platform finance user reaches the bill reads opened to
// it and the routes of its self-service, and no other user-level route;
// RequireRootOr admits root users and the listed roles only; a platform
// finance user, like a channel supplier, is refused with an access token; and
// optional authentication leaves a platform finance user anonymous.
func TestPlatformFinanceAuthGate(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) }
	router := gin.New()
	api := router.Group("/api")
	api.GET("/verify/methods", UserAuth(), ok)
	api.POST("/verify", UserAuth(), ok)
	self := api.Group("/user").Group("/", UserAuth())
	self.GET("/self", ok)
	self.PUT("/self", ok)
	api.GET("/token/", UserAuth(), ok)
	api.GET("/receivable_bill/daily", PlatformFinanceAuth(), RequireRootOr(common.RolePlatformFinanceUser), ok)
	api.GET("/payable_bill/providers", PlatformFinanceAuth(), RequireRootOr(common.RoleChannelSupplierUser, common.RolePlatformFinanceUser), ok)
	api.GET("/payable_bill/usages", ChannelSupplierAuth(), RequireRootOr(common.RoleChannelSupplierUser), ok)
	api.GET("/pricing", TryUserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")}) })
	request := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	users := map[int]*model.User{}
	sessions := map[int]string{}
	legacyTokens := map[int]string{}
	for _, role := range []int{common.RoleCommonUser, common.RolePlatformFinanceUser, common.RoleChannelSupplierUser, common.RoleAdminUser, common.RoleRootUser} {
		legacyTokens[role] = fmt.Sprintf("finance-gate-legacy-%d", role)
		user := createMiddlewarePATUser(t, fmt.Sprintf("finance-gate-%d", role), legacyTokens[role])
		require.NoError(t, model.DB.Model(user).Update("role", role).Error)
		bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "finance-gate-test")
		require.NoError(t, err)
		users[role], sessions[role] = user, bundle.AccessToken
	}
	financePAT, _ := createMiddlewareScopedToken(t, users[common.RolePlatformFinanceUser].Id, 0, "profile:read")
	supplierPAT, _ := createMiddlewareScopedToken(t, users[common.RoleChannelSupplierUser].Id, 0, "profile:read")
	credentials := map[string]string{
		"common user session":           sessions[common.RoleCommonUser],
		"platform finance session":      sessions[common.RolePlatformFinanceUser],
		"channel supplier session":      sessions[common.RoleChannelSupplierUser],
		"administrator session":         sessions[common.RoleAdminUser],
		"root session":                  sessions[common.RoleRootUser],
		"platform finance scoped PAT":   financePAT,
		"platform finance legacy token": legacyTokens[common.RolePlatformFinanceUser],
		"channel supplier scoped PAT":   supplierPAT,
	}

	for _, test := range []struct {
		credential string
		routes     []string
		status     int
		code       string
	}{
		{credential: "platform finance session", routes: []string{"GET /api/user/self", "GET /api/token/", "GET /api/payable_bill/usages"}, status: http.StatusForbidden, code: "AUTH_INSUFFICIENT_PRIVILEGE"},
		{credential: "platform finance session", routes: []string{"GET /api/verify/methods", "POST /api/verify", "PUT /api/user/self", "GET /api/receivable_bill/daily", "GET /api/payable_bill/providers"}, status: http.StatusOK},
		{credential: "common user session", routes: []string{"GET /api/user/self"}, status: http.StatusOK},
		{credential: "common user session", routes: []string{"GET /api/receivable_bill/daily"}, status: http.StatusForbidden, code: "AUTH_INSUFFICIENT_PRIVILEGE"},
		{credential: "channel supplier session", routes: []string{"GET /api/receivable_bill/daily"}, status: http.StatusForbidden, code: "AUTH_INSUFFICIENT_PRIVILEGE"},
		{credential: "administrator session", routes: []string{"GET /api/receivable_bill/daily"}, status: http.StatusForbidden, code: "AUTH_INSUFFICIENT_PRIVILEGE"},
		{credential: "channel supplier session", routes: []string{"GET /api/payable_bill/providers"}, status: http.StatusOK},
		{credential: "administrator session", routes: []string{"GET /api/payable_bill/providers"}, status: http.StatusForbidden, code: "AUTH_INSUFFICIENT_PRIVILEGE"},
		{credential: "root session", routes: []string{"GET /api/receivable_bill/daily", "GET /api/payable_bill/providers"}, status: http.StatusOK},
		{credential: "platform finance scoped PAT", routes: []string{"PUT /api/user/self"}, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED"},
		{credential: "platform finance legacy token", routes: []string{"GET /api/receivable_bill/daily"}, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED"},
		{credential: "channel supplier scoped PAT", routes: []string{"GET /api/payable_bill/providers"}, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED"},
	} {
		for _, route := range test.routes {
			t.Run(test.credential+" "+route, func(t *testing.T) {
				method, path, _ := strings.Cut(route, " ")
				response := request(method, path, credentials[test.credential])
				assert.Equal(t, test.status, response.Code, response.Body.String())
				if test.code != "" {
					assert.Contains(t, response.Body.String(), `"code":"`+test.code+`"`)
				}
			})
		}
	}

	// Optional authentication, which the OAuth binding flow also goes through,
	// leaves a platform finance user anonymous with a session or a token alike.
	for _, test := range []struct {
		credential string
		wantID     int
	}{
		{credential: "platform finance session"},
		{credential: "platform finance scoped PAT"},
		{credential: "common user session", wantID: users[common.RoleCommonUser].Id},
	} {
		t.Run(test.credential+" GET /api/pricing", func(t *testing.T) {
			response := request(http.MethodGet, "/api/pricing", credentials[test.credential])
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var body struct {
				ID int `json:"id"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.Equal(t, test.wantID, body.ID)
		})
	}
}

func TestRequireAdminRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		role   int
		status int
		called bool
	}{
		{role: common.RoleChannelSupplierUser, status: http.StatusForbidden},
		{role: common.RoleAdminUser, status: http.StatusNoContent, called: true},
		{role: common.RoleRootUser, status: http.StatusNoContent, called: true},
	} {
		t.Run(fmt.Sprintf("role_%d", test.role), func(t *testing.T) {
			called := false
			router := gin.New()
			setRole := func(c *gin.Context) { c.Set("role", test.role) }
			router.GET("/api/channel/test", setRole, RequireAdminRole(), func(c *gin.Context) {
				called = true
				c.Status(http.StatusNoContent)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/channel/test", nil))
			assert.Equal(t, test.status, response.Code, response.Body.String())
			assert.Equal(t, test.called, called)
			if !test.called {
				assert.Contains(t, response.Body.String(), `"code":"AUTH_INSUFFICIENT_PRIVILEGE"`)
			}
		})
	}
}

func TestAPIKeyFromWebSocketSubprotocol(t *testing.T) {
	tests := []struct {
		name      string
		protocols string
		wantKey   string
		wantOK    bool
	}{
		{
			name:      "responses protocol only",
			protocols: "responses",
			wantOK:    false,
		},
		{
			name:      "realtime protocol only",
			protocols: "realtime",
			wantOK:    false,
		},
		{
			name:      "responses with insecure key",
			protocols: "responses, openai-insecure-api-key.sk-test",
			wantKey:   "sk-test",
			wantOK:    true,
		},
		{
			name:      "realtime with beta and insecure key",
			protocols: "realtime, openai-insecure-api-key.sk-realtime, openai-beta.realtime-v1",
			wantKey:   "sk-realtime",
			wantOK:    true,
		},
		{
			name:      "empty insecure key",
			protocols: "responses, openai-insecure-api-key.",
			wantOK:    false,
		},
		{
			name:      "bare insecure marker is not a key",
			protocols: "openai-insecure-api-key",
			wantOK:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotKey, gotOK := apiKeyFromWebSocketSubprotocol(tt.protocols)
			assert.Equal(t, tt.wantOK, gotOK)
			assert.Equal(t, tt.wantKey, gotKey)
		})
	}
}

func TestApplyWebSocketSubprotocolAuthorizationDoesNotOverrideProtocolOnly(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Set("Sec-WebSocket-Protocol", "responses")
	header.Add("Sec-WebSocket-Protocol", "openai-beta.realtime-v1")

	assert.False(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-original", header.Get("Authorization"))
}

func TestApplyWebSocketSubprotocolAuthorizationOverridesWithInsecureKey(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Set("Sec-WebSocket-Protocol", "responses, openai-insecure-api-key.sk-from-protocol")

	assert.True(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-from-protocol", header.Get("Authorization"))
}

func TestApplyWebSocketSubprotocolAuthorizationReadsRepeatedHeaders(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Add("Sec-WebSocket-Protocol", "responses")
	header.Add("Sec-WebSocket-Protocol", "openai-insecure-api-key.sk-later-field")

	assert.True(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-later-field", header.Get("Authorization"))
}
