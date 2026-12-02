package model

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	WecomRobotSendSuccess = "success"
	WecomRobotSendFailed  = "failed"
	// WecomRobotWebhookURLPrefix is the only address a robot may send to; a robot stores just the key.
	WecomRobotWebhookURLPrefix = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key="
	// WecomRobotNameMaxLength is the most characters a robot name may have.
	WecomRobotNameMaxLength = 64
)

const wecomRobotDefaultLanguage = "zh-CN"

var wecomRobotLanguages = []string{"zh-CN", "zh-TW", "en"}

var wecomWebhookKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

var ErrWecomRobotNotFound = errors.New("Robot does not exist")

// WecomRobot is a WeCom group robot. The key is never serialized, and LastError holds
// a common.Message as JSON for the controller to decode.
type WecomRobot struct {
	Id             int    `json:"id"`
	Name           string `json:"name" gorm:"size:64;not null"`
	WebhookKey     string `json:"-" gorm:"column:webhook_key;size:128;not null"`
	Language       string `json:"language" gorm:"size:16;not null"`
	Enabled        bool   `json:"enabled" gorm:"not null"`
	LastSentAt     int64  `json:"last_sent_at"`
	LastSendStatus string `json:"last_send_status" gorm:"size:16"`
	LastError      string `json:"-" gorm:"type:text"`
	CreatedTime    int64  `json:"created_time"`
	UpdatedTime    int64  `json:"updated_time"`
}

func (WecomRobot) TableName() string { return "wecom_robots" }

type WecomRobotInput struct {
	Name       string `json:"name"`
	WebhookURL string `json:"webhook_url"`
	Language   string `json:"language"`
	// Enabled nil means enabled when creating and the stored value when editing.
	Enabled *bool `json:"enabled"`
}

// WecomRobotFieldError reports the request field that failed validation.
// Field is the request field name; Message is the English message key.
type WecomRobotFieldError struct{ Field, Message string }

func (e *WecomRobotFieldError) Error() string { return e.Message }

// ParseWecomWebhookKey returns the key of a WeCom group robot address, and false when
// the address is anything else. Other query parameters and the fragment are ignored.
func ParseWecomWebhookKey(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), "qyapi.weixin.qq.com") ||
		parsed.Port() != "" || parsed.User != nil || parsed.Path != "/cgi-bin/webhook/send" {
		return "", false
	}
	key := parsed.Query().Get("key")
	if !wecomWebhookKeyPattern.MatchString(key) {
		return "", false
	}
	return key, true
}

// MaskWecomWebhookKey returns the full address with the key hidden but for its last 4 characters.
func MaskWecomWebhookKey(key string) string {
	if len(key) >= 8 {
		return WecomRobotWebhookURLPrefix + "****" + key[len(key)-4:]
	}
	return WecomRobotWebhookURLPrefix + "****"
}

// normalizeWecomRobotInput validates a create or edit request. The returned key is empty
// when editing with an empty address, which means keep the stored key; the same goes for
// the language.
func normalizeWecomRobotInput(input WecomRobotInput, editing bool) (name, key, language string, err error) {
	name = strings.TrimSpace(input.Name)
	nameLen := utf8.RuneCountInString(name)
	if nameLen == 0 {
		return "", "", "", &WecomRobotFieldError{Field: "name", Message: "Robot name is required"}
	}
	if nameLen > WecomRobotNameMaxLength {
		return "", "", "", &WecomRobotFieldError{Field: "name", Message: "Robot name must not exceed 64 characters"}
	}
	if strings.TrimSpace(input.WebhookURL) != "" {
		var ok bool
		key, ok = ParseWecomWebhookKey(input.WebhookURL)
		if !ok {
			return "", "", "", &WecomRobotFieldError{Field: "webhook_url", Message: "Webhook URL must be a WeCom group robot address: https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..."}
		}
	} else if !editing {
		return "", "", "", &WecomRobotFieldError{Field: "webhook_url", Message: "Webhook URL is required"}
	}
	// An empty language means the default when creating and the stored language when editing.
	language = strings.TrimSpace(input.Language)
	if language == "" && !editing {
		language = wecomRobotDefaultLanguage
	}
	if language != "" && !slices.Contains(wecomRobotLanguages, language) {
		return "", "", "", &WecomRobotFieldError{Field: "language", Message: "Unsupported message language"}
	}
	return name, key, language, nil
}

// ensureWecomRobotUnique rejects a name used, ignoring case, or a key used by a robot
// other than excludeID (0 when creating). key is empty when it is not being set.
func ensureWecomRobotUnique(tx *gorm.DB, name, key string, excludeID int) error {
	var others []WecomRobot
	if err := tx.Select("id", "name", "webhook_key").Where("id <> ?", excludeID).Find(&others).Error; err != nil {
		return err
	}
	for _, other := range others {
		if strings.EqualFold(other.Name, name) {
			return &WecomRobotFieldError{Field: "name", Message: "A robot with this name already exists"}
		}
	}
	for _, other := range others {
		if key != "" && other.WebhookKey == key {
			return &WecomRobotFieldError{Field: "webhook_url", Message: "Another robot already uses this webhook URL"}
		}
	}
	return nil
}

// wecomRobotDB keeps the key out of SQL logs even with DEBUG=true; failed SQL is dropped too.
func wecomRobotDB() *gorm.DB {
	return DB.Session(&gorm.Session{Logger: logger.Discard})
}

func ListWecomRobots() ([]*WecomRobot, error) {
	var robots []*WecomRobot
	if err := wecomRobotDB().Order("id asc").Find(&robots).Error; err != nil {
		return nil, err
	}
	return robots, nil
}

// GetWecomRobot returns the robot with its key.
func GetWecomRobot(id int) (*WecomRobot, error) {
	var robot WecomRobot
	if err := wecomRobotDB().First(&robot, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWecomRobotNotFound
		}
		return nil, err
	}
	return &robot, nil
}

func CreateWecomRobot(input WecomRobotInput) (*WecomRobot, error) {
	name, key, language, err := normalizeWecomRobotInput(input, false)
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	robot := &WecomRobot{
		Name: name, WebhookKey: key, Language: language, Enabled: input.Enabled == nil || *input.Enabled,
		CreatedTime: now, UpdatedTime: now,
	}
	err = wecomRobotDB().Transaction(func(tx *gorm.DB) error {
		if err := ensureWecomRobotUnique(tx, name, key, 0); err != nil {
			return err
		}
		return tx.Create(robot).Error
	})
	if err != nil {
		return nil, err
	}
	return robot, nil
}

// UpdateWecomRobot saves an edit. keyChanged is true when a different key was saved, which
// also clears the last send state, as that state belongs to the old address.
func UpdateWecomRobot(id int, input WecomRobotInput) (robot *WecomRobot, keyChanged bool, err error) {
	name, key, language, err := normalizeWecomRobotInput(input, true)
	if err != nil {
		return nil, false, err
	}
	var stored WecomRobot
	err = wecomRobotDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&stored, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWecomRobotNotFound
			}
			return err
		}
		if err := ensureWecomRobotUnique(tx, name, key, id); err != nil {
			return err
		}
		stored.Name, stored.UpdatedTime = name, common.GetTimestamp()
		if language != "" {
			stored.Language = language
		}
		if input.Enabled != nil {
			stored.Enabled = *input.Enabled
		}
		columns := map[string]any{
			"name": stored.Name, "language": stored.Language, "enabled": stored.Enabled, "updated_time": stored.UpdatedTime,
		}
		if key != "" && key != stored.WebhookKey {
			keyChanged = true
			stored.WebhookKey = key
			stored.LastSentAt, stored.LastSendStatus, stored.LastError = 0, "", ""
			columns["webhook_key"] = key
			columns["last_sent_at"], columns["last_send_status"], columns["last_error"] = 0, "", ""
		}
		return tx.Model(&WecomRobot{}).Where("id = ?", id).Updates(columns).Error
	})
	if err != nil {
		return nil, false, err
	}
	return &stored, keyChanged, nil
}

// DeleteWecomRobot deletes the row for good and returns it, with the number of reminders
// that listed it, which the same transaction takes it out of. The robot is locked before the
// reminders are read: a reminder being saved with the robot holds that lock until it commits
// (see lockReminderWecomRobots), so the reminders read here include it, and a save that comes
// after the deletion no longer finds the robot.
func DeleteWecomRobot(id int) (*WecomRobot, int64, error) {
	var robot WecomRobot
	var affected int64
	err := wecomRobotDB().Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&robot, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWecomRobotNotFound
			}
			return err
		}
		var err error
		if affected, err = RemoveWecomRobotFromReminders(tx, id); err != nil {
			return err
		}
		return tx.Delete(&WecomRobot{}, id).Error
	})
	if err != nil {
		return nil, 0, err
	}
	return &robot, affected, nil
}

// RecordWecomRobotSend stores the result of a send made with key: a failure keeps its
// reason, a success clears it. A robot deleted meanwhile is skipped, and so is one whose key
// changed since, as the change cleared its state for the new address; the key is checked
// in the same statement, so the result never lands on that cleared state.
func RecordWecomRobotSend(id int, key string, sentAt int64, failure *common.Message) error {
	columns := map[string]any{"last_sent_at": sentAt, "last_send_status": WecomRobotSendSuccess, "last_error": ""}
	if failure != nil {
		data, err := common.Marshal(failure)
		if err != nil {
			return err
		}
		columns["last_send_status"], columns["last_error"] = WecomRobotSendFailed, string(data)
	}
	return wecomRobotDB().Model(&WecomRobot{}).Where("id = ? AND webhook_key = ?", id, key).Updates(columns).Error
}
