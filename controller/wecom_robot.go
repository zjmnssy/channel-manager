package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// wecomRobotView is a robot as the console sees it: no key, the masked address, and the
// last failure as a message object. The outer LastError hides the model's hidden one.
type wecomRobotView struct {
	model.WecomRobot
	WebhookURLMasked string          `json:"webhook_url_masked"`
	LastError        *common.Message `json:"last_error"`
}

func newWecomRobotView(robot *model.WecomRobot) wecomRobotView {
	view := wecomRobotView{WecomRobot: *robot, WebhookURLMasked: model.MaskWecomWebhookKey(robot.WebhookKey)}
	if robot.LastError != "" {
		var failure common.Message
		if err := common.UnmarshalJsonStr(robot.LastError, &failure); err == nil {
			view.LastError = &failure
		}
	}
	return view
}

// recordWecomRobotAudit records a create, edit, delete or test of a robot, successes and
// failures alike, and marks the request as logged so the fallback audit skips it. The
// params never carry the address or the key.
func recordWecomRobotAudit(c *gin.Context, action string, params model.AuditFields, success bool) {
	content := auditContentEN(action, params)
	if !success {
		content = "Failed to change the WeCom robot"
		if action == "wecom_robot.test" {
			content = "Failed to send the WeCom test message"
		}
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, params,
		auditOperatorInfo(c), &model.AuditRequestInfo{
			Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success,
		}, c)
	markAuditLogged(c)
}

// respondWecomRobotError answers a validation failure with the offending field, a missing
// robot as "Robot does not exist", and any other error as a plain API error. It never
// echoes the request.
func respondWecomRobotError(c *gin.Context, err error) {
	var fieldErr *model.WecomRobotFieldError
	if errors.As(err, &fieldErr) {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(fieldErr.Message), gin.H{"field": fieldErr.Field})
		return
	}
	if errors.Is(err, model.ErrWecomRobotNotFound) {
		common.ApiErrorT(c, "Robot does not exist")
		return
	}
	common.ApiError(c, err)
}

func GetWecomRobots(c *gin.Context) {
	robots, err := model.ListWecomRobots()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]wecomRobotView, 0, len(robots))
	for _, robot := range robots {
		views = append(views, newWecomRobotView(robot))
	}
	common.ApiSuccess(c, views)
}

func CreateWecomRobot(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordWecomRobotAudit(c, "wecom_robot.create", params, success) }()

	var input model.WecomRobotInput
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// A failed create still names the robot it tried, so a duplicate can be traced. A name over
	// the limit is left out, not cut: it may be a Webhook URL pasted into the name box, key and all.
	if name := strings.TrimSpace(input.Name); utf8.RuneCountInString(name) <= model.WecomRobotNameMaxLength {
		params["name"] = name
	}
	robot, err := model.CreateWecomRobot(input)
	if err != nil {
		respondWecomRobotError(c, err)
		return
	}
	success = true
	params["robot_id"], params["name"], params["enabled"], params["language"] = robot.Id, robot.Name, robot.Enabled, robot.Language
	common.ApiSuccess(c, newWecomRobotView(robot))
}

func UpdateWecomRobot(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordWecomRobotAudit(c, "wecom_robot.update", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["robot_id"] = id
	var input model.WecomRobotInput
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	robot, keyChanged, err := model.UpdateWecomRobot(id, input)
	if err != nil {
		respondWecomRobotError(c, err)
		return
	}
	success = true
	params["name"], params["enabled"], params["language"], params["webhook_changed"] = robot.Name, robot.Enabled, robot.Language, keyChanged
	common.ApiSuccess(c, newWecomRobotView(robot))
}

func DeleteWecomRobot(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordWecomRobotAudit(c, "wecom_robot.delete", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["robot_id"] = id
	robot, affectedReminders, err := model.DeleteWecomRobot(id)
	if err != nil {
		respondWecomRobotError(c, err)
		return
	}
	success = true
	params["name"], params["affected_reminders"] = robot.Name, affectedReminders
	common.ApiSuccess(c, gin.H{"affected_reminders": affectedReminders})
}

// SendWecomRobotTest sends one test message to the robot now, enabled or not, in the
// robot's own language, and answers with the result of that one send.
func SendWecomRobotTest(c *gin.Context) {
	params := model.AuditFields{}
	success := false
	defer func() { recordWecomRobotAudit(c, "wecom_robot.test", params, success) }()

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	params["robot_id"] = id
	robot, err := model.GetWecomRobot(id)
	if err != nil {
		respondWecomRobotError(c, err)
		return
	}
	params["name"] = robot.Name
	content := "**" + i18n.Translate(robot.Language, i18n.MsgWecomRobotTestTitle) + "**\n" +
		i18n.Translate(robot.Language, i18n.MsgWecomRobotTestContent, map[string]any{"System": common.SystemName, "Name": robot.Name})
	failure := service.SendWecomRobotTestMessage(robot, service.WecomMessage{Type: service.WecomMessageMarkdown, Content: content})
	if failure != nil {
		if code, ok := failure.Params["errcode"]; ok {
			params["errcode"] = code
		}
		common.ApiError(c, failure)
		return
	}
	success = true
	common.ApiSuccessT(c, "Test message sent", nil)
}
