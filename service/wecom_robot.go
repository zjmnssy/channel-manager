package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// WecomMessageType is the msgtype of a WeCom group robot message.
type WecomMessageType string

const (
	WecomMessageText     WecomMessageType = "text"
	WecomMessageMarkdown WecomMessageType = "markdown"
)

// WecomMessage is one message for a WeCom group robot.
type WecomMessage struct {
	Type    WecomMessageType
	Content string
}

// WecomSendOptions are the limits of sending to WeCom group robots.
type WecomSendOptions struct {
	BaseURL        string          // the send address up to the key
	Gap            time.Duration   // the least time from the end of one send to a robot to the next
	Timeout        time.Duration   // one request, direct or through the Worker, reading the response included
	RetryDelays    []time.Duration // the waits before the first and second retry of a transient failure
	RateLimitDelay time.Duration   // the wait before retrying a send WeCom rate limited
	QueueSize      int             // the messages one robot's queue holds
	MaxAttempts    int             // the sends of one queued message, retries included
}

// WecomRobotSendOptions is read at each use, so tests can point BaseURL at a fake server
// and shorten the waits, as with ReceivableBillClientOptions.
var WecomRobotSendOptions = WecomSendOptions{
	BaseURL:        model.WecomRobotWebhookURLPrefix,
	Gap:            3 * time.Second,
	Timeout:        10 * time.Second,
	RetryDelays:    []time.Duration{2 * time.Second, 4 * time.Second},
	RateLimitDelay: time.Minute,
	QueueSize:      100,
	MaxAttempts:    3,
}

const (
	wecomTextLimit     = 2048 // bytes of text content WeCom accepts
	wecomMarkdownLimit = 4096 // bytes of Markdown content WeCom accepts
	wecomResponseLimit = 64 << 10
	wecomErrmsgLimit   = 500 // characters of WeCom's errmsg kept in a failure
)

// wecomRetryKind says whether a failed send is retried, and after which wait.
type wecomRetryKind int

const (
	wecomNoRetry             wecomRetryKind = iota
	wecomRetryAfterDelays                   // network, HTTP 429/5xx, unrecognized response, system busy
	wecomRetryAfterRateLimit                // errcode 45009 and 45033
)

// TruncateWecomContent cuts content longer than WeCom accepts, 2048 bytes of text or 4096
// bytes of Markdown, at a character boundary and ends it with "…" within the limit.
func TruncateWecomContent(kind WecomMessageType, content string) string {
	limit := wecomTextLimit
	if kind == WecomMessageMarkdown {
		limit = wecomMarkdownLimit
	}
	if len(content) <= limit {
		return content
	}
	const ellipsis = "…"
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	return content[:cut] + ellipsis
}

// SendWecomRobotMessage queues a message for each robot and returns without waiting for
// the sends. A robot that does not exist or is disabled is skipped; the others get what
// render builds in their language.
func SendWecomRobotMessage(robotIDs []int, render func(lang string) WecomMessage) {
	for _, id := range robotIDs {
		robot := enabledWecomRobot(id)
		if robot == nil {
			continue
		}
		message := render(robot.Language)
		message.Content = TruncateWecomContent(message.Type, message.Content)
		queueWecomMessage(robot, message)
	}
}

// enabledWecomRobot reads a robot that is to get a message, and returns nil when it is gone
// or disabled. A database error also returns nil and is logged with its text: the robot is
// read by ID, so no key is in the statement.
func enabledWecomRobot(id int) *model.WecomRobot {
	robot, err := model.GetWecomRobot(id)
	if err != nil {
		if !errors.Is(err, model.ErrWecomRobotNotFound) {
			common.SysError(common.LogText("WeCom robot #%d could not be read from the database: %v", id, err))
		}
		return nil
	}
	if !robot.Enabled {
		return nil
	}
	return robot
}

// SendWecomRobotTestMessage sends one message to the robot now, enabled or not. It waits
// for the robot's gap but neither queues nor retries, records the result as the robot's
// last send, and returns nil on success or the reason of the failure.
func SendWecomRobotTestMessage(robot *model.WecomRobot, message WecomMessage) *common.Message {
	message.Content = TruncateWecomContent(message.Type, message.Content)
	failure, _ := sendWecomPaced(robot.Id, robot.WebhookKey, message)
	recordWecomSend(robot, failure)
	return failure
}

// wecomQueue holds the messages waiting for one robot; one worker sends them in order.
type wecomQueue struct {
	messages chan WecomMessage
	// fullReportedAt is when a message discarded for a full queue was last logged and
	// recorded. It lives and goes with the queue, guarded by wecomQueues.
	fullReportedAt time.Time
}

var wecomQueues = struct {
	sync.Mutex
	byRobot map[int]*wecomQueue
}{byRobot: map[int]*wecomQueue{}}

// queueWecomMessage adds a message to the robot's queue, creating the queue and its worker
// when the robot has none. A full queue discards the message; that is logged and recorded
// as the robot's last send at most once a minute, with the key the robot had when queued.
func queueWecomMessage(robot *model.WecomRobot, message WecomMessage) {
	wecomQueues.Lock()
	queue := wecomQueues.byRobot[robot.Id]
	if queue == nil {
		queue = &wecomQueue{messages: make(chan WecomMessage, WecomRobotSendOptions.QueueSize)}
		wecomQueues.byRobot[robot.Id] = queue
		go runWecomQueue(robot.Id, queue)
	}
	select {
	case queue.messages <- message:
		wecomQueues.Unlock()
		return
	default:
	}
	report := time.Since(queue.fullReportedAt) >= time.Minute
	if report {
		queue.fullReportedAt = time.Now()
	}
	wecomQueues.Unlock()
	if !report {
		return
	}
	common.SysError(common.LogText("WeCom robot #%d queue is full, a message was discarded", robot.Id))
	err := model.RecordWecomRobotSend(robot.Id, robot.WebhookKey, common.GetTimestamp(),
		common.NewMessage("Too many queued messages, the message was discarded"))
	if err != nil {
		logWecomSendStatusError(robot, err)
	}
}

// runWecomQueue sends the robot's queued messages in order and exits once the queue is
// empty, so a deleted robot leaves no worker behind; the next message starts a new one.
func runWecomQueue(robotID int, queue *wecomQueue) {
	for {
		select {
		case message := <-queue.messages:
			deliverQueuedWecomMessage(robotID, message)
			continue
		default:
		}
		// queueWecomMessage adds messages under the same lock, so a queue still empty here
		// gets nothing more before it leaves the table.
		wecomQueues.Lock()
		if len(queue.messages) > 0 {
			wecomQueues.Unlock()
			continue
		}
		delete(wecomQueues.byRobot, robotID)
		wecomQueues.Unlock()
		return
	}
}

// attemptWecomDelivery sends a message to the robot as it is now, reading it again before
// every attempt, retries included: a robot deleted or disabled meanwhile stops the delivery
// and comes back as a nil robot, and a changed address is used. A failure is retried as its
// kind allows, up to MaxAttempts sends in all. It returns the robot as read for the last
// attempt together with the reason that attempt failed, or nil on success; recording the
// result is the caller's to do, so it lands only while that address is current.
func attemptWecomDelivery(robotID int, message WecomMessage) (*model.WecomRobot, *common.Message) {
	for attempt := 1; ; attempt++ {
		robot := enabledWecomRobot(robotID)
		if robot == nil {
			return nil, nil
		}
		failure, retry := sendWecomPaced(robot.Id, robot.WebhookKey, message)
		if failure == nil || retry == wecomNoRetry || attempt >= WecomRobotSendOptions.MaxAttempts {
			return robot, failure
		}
		delay := WecomRobotSendOptions.RateLimitDelay
		if retry == wecomRetryAfterDelays {
			delay = 0
			if delays := WecomRobotSendOptions.RetryDelays; len(delays) > 0 {
				// The first retry waits delays[0], the second delays[1]; any later one the last.
				delay = delays[min(attempt-1, len(delays)-1)]
			}
		}
		time.Sleep(delay)
	}
}

// deliverQueuedWecomMessage sends a queued message with attemptWecomDelivery: a robot
// deleted or disabled meanwhile drops the message without recording anything, and any other
// outcome is recorded as the robot's last send. A panic is logged and the worker goes on
// with the next message.
func deliverQueuedWecomMessage(robotID int, message WecomMessage) {
	defer func() {
		if recovered := recover(); recovered != nil {
			common.SysError(common.LogText("WeCom robot #%d send worker panicked: %v", robotID, recovered))
		}
	}()
	robot, failure := attemptWecomDelivery(robotID, message)
	if robot == nil {
		return
	}
	recordWecomSend(robot, failure)
}

// SendWecomRobotMessageSync sends one message to the robot and waits for the outcome, which
// a queued send cannot report. The content is the caller's, already written in the language
// it is to be read in, and is cut to what WeCom accepts. The send keeps the robot's gap and
// the retry rules of a queued send and is recorded as the robot's last send, so both ways of
// sending leave the same trail. It returns nil on success or the reason of the failure.
//
// A robot that is disabled is a failure, not a message silently dropped: the caller shows it
// so the operator can see that the notice did not go out. The same reason covers a robot
// disabled or deleted between this check and a send, which only a concurrent edit can do.
func SendWecomRobotMessageSync(robot *model.WecomRobot, message WecomMessage) *common.Message {
	if !robot.Enabled {
		return common.NewMessage("The robot is disabled")
	}
	message.Content = TruncateWecomContent(message.Type, message.Content)
	sent, failure := attemptWecomDelivery(robot.Id, message)
	if sent == nil {
		return common.NewMessage("The robot is disabled")
	}
	recordWecomSend(sent, failure)
	return failure
}

// recordWecomSend stores the final result of a send as the robot's last send, unless the
// robot was deleted or its key changed since, and logs a failure with the robot's ID, name
// and the reason's errcode or HTTP status, never the address or the key.
func recordWecomSend(robot *model.WecomRobot, failure *common.Message) {
	if err := model.RecordWecomRobotSend(robot.Id, robot.WebhookKey, common.GetTimestamp(), failure); err != nil {
		logWecomSendStatusError(robot, err)
	}
	if failure == nil {
		return
	}
	reason := failure.Key
	if code, ok := failure.Params["errcode"]; ok {
		reason += fmt.Sprintf(" (errcode %v)", code)
	} else if status, ok := failure.Params["status"]; ok {
		reason += fmt.Sprintf(" (HTTP %v)", status)
	}
	common.SysError(common.LogText("WeCom robot #%d (%s) failed to send a message: %s", robot.Id, robot.Name, reason))
}

// logWecomSendStatusError logs that the robot's send status could not be saved, with the
// database error's text. The statement carries the key, so a key in the text is masked.
func logWecomSendStatusError(robot *model.WecomRobot, err error) {
	text := err.Error()
	if robot.WebhookKey != "" {
		text = strings.ReplaceAll(text, robot.WebhookKey, "****")
	}
	common.SysError(common.LogText("WeCom robot #%d send status could not be saved: %s", robot.Id, text))
}

// wecomPacer keeps WecomRobotSendOptions.Gap between the sends to one robot, queued and
// test messages alike.
type wecomPacer struct {
	mutex   sync.Mutex
	lastEnd time.Time
}

var wecomPacers = struct {
	sync.Mutex
	byRobot map[int]*wecomPacer
}{byRobot: map[int]*wecomPacer{}}

// sendWecomPaced sends once to the robot when Gap has passed since its previous send
// ended. The robot's lock is held through the request, so a test message never overlaps a
// queued send, and timing from the end keeps the gap WeCom sees even after a slow request.
func sendWecomPaced(robotID int, key string, message WecomMessage) (*common.Message, wecomRetryKind) {
	wecomPacers.Lock()
	pacer := wecomPacers.byRobot[robotID]
	if pacer == nil {
		pacer = &wecomPacer{}
		wecomPacers.byRobot[robotID] = pacer
	}
	wecomPacers.Unlock()

	pacer.mutex.Lock()
	defer pacer.mutex.Unlock()
	time.Sleep(time.Until(pacer.lastEnd.Add(WecomRobotSendOptions.Gap)))
	failure, retry := sendWecomOnce(key, message)
	pacer.lastEnd = time.Now()
	return failure, retry
}

// sendWecomOnce posts one message with the robot's key and classifies the outcome. Success
// is HTTP 2xx with errcode 0. The request, direct or through the Worker, and the reading of
// the response are bounded by Timeout. No failure carries the key or the address: the
// errors of the HTTP stack name the URL, so they become fixed reasons, and a key in errmsg
// is masked.
func sendWecomOnce(key string, message WecomMessage) (*common.Message, wecomRetryKind) {
	ctx, cancel := context.WithTimeout(context.Background(), WecomRobotSendOptions.Timeout)
	defer cancel()
	payload, err := common.MarshalNoHTMLEscape(map[string]any{
		"msgtype":            message.Type,
		string(message.Type): map[string]string{"content": message.Content},
	})
	if err != nil {
		return common.NewMessage("Internal error: {{detail}}", map[string]any{"detail": err.Error()}), wecomNoRetry
	}
	address := WecomRobotSendOptions.BaseURL + url.QueryEscape(key)
	// Checked before choosing the way out, so a blocked address gets this reason with the
	// Worker on too, where the Worker request would fail the same check as a Worker failure.
	if err := ValidateSSRFProtectedFetchURL(address); err != nil {
		return common.NewMessage("The WeCom address is blocked by the request protection settings"), wecomNoRetry
	}

	var response *http.Response
	if system_setting.EnableWorker() {
		response, err = DoWorkerRequestContext(ctx, &WorkerRequest{
			URL:     address,
			Key:     system_setting.WorkerValidKey,
			Method:  http.MethodPost,
			Headers: map[string]string{"Content-Type": "application/json"},
			Body:    payload,
		})
		if err != nil {
			return common.NewMessage("Could not send through the Worker proxy"), wecomRetryAfterDelays
		}
	} else {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(payload))
		if err != nil {
			return common.NewMessage("Could not connect to the WeCom server"), wecomNoRetry
		}
		request.Header.Set("Content-Type", "application/json")
		// The shared client follows redirects and uses the global timeout; only its
		// Transport, with the SSRF dial check, is reused.
		client := &http.Client{
			Transport:     GetSSRFProtectedHTTPClient().Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		response, err = client.Do(request)
		if err != nil {
			return common.NewMessage("Could not connect to the WeCom server"), wecomRetryAfterDelays
		}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, wecomResponseLimit))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		retry := wecomNoRetry
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			retry = wecomRetryAfterDelays
		}
		return common.NewMessage("WeCom server returned HTTP {{status}}", map[string]any{"status": response.StatusCode}), retry
	}
	if err != nil {
		return common.NewMessage("Could not connect to the WeCom server"), wecomRetryAfterDelays
	}

	var result struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if common.Unmarshal(body, &result) != nil || result.ErrCode == nil {
		return common.NewMessage("WeCom server returned an unrecognized response"), wecomRetryAfterDelays
	}
	params := map[string]any{"errcode": *result.ErrCode}
	switch *result.ErrCode {
	case 0:
		return nil, wecomNoRetry
	case 93000:
		return common.NewMessage("The robot address is invalid, or the robot has been removed from the group chat", params), wecomNoRetry
	case 93004:
		return common.NewMessage("The robot has been disabled in WeCom", params), wecomNoRetry
	case 45009, 45033:
		return common.NewMessage("Sending too frequently, please try again later", params), wecomRetryAfterRateLimit
	case 45002:
		return common.NewMessage("The message exceeds the WeCom length limit", params), wecomNoRetry
	}
	errmsg := result.ErrMsg
	if key != "" {
		errmsg = strings.ReplaceAll(errmsg, key, "****")
	}
	params["errmsg"] = truncateText(errmsg, wecomErrmsgLimit)
	retry := wecomNoRetry
	if *result.ErrCode == -1 { // system busy
		retry = wecomRetryAfterDelays
	}
	return common.NewMessage("WeCom returned error {{errcode}}: {{errmsg}}", params), retry
}
