package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// ReminderEmailSendOptions is how a reminder email is sent and how long it may take.
type ReminderEmailSendOptions struct {
	// Send delivers one email; the receiver holds every recipient, joined with ";".
	Send func(subject, receiver, content string) error
	// Timeout is how long the send may take before it counts as failed.
	Timeout time.Duration
}

// ReminderEmailOptions is read at each use, so tests can put in a fake send and shorten the
// wait, as with WecomRobotSendOptions.
//
// The wait is there because common.SendEmail sets no deadline on its SMTP connection: a
// server that stops answering would otherwise hold a scan up for as long as the operating
// system lets the connection live.
var ReminderEmailOptions = ReminderEmailSendOptions{
	Send:    common.SendEmail,
	Timeout: 60 * time.Second,
}

// SendReminderEmail sends one email carrying the reminder to every recipient at once, in
// Simplified Chinese like the rest of a reminder, and returns nil on success or the reason
// of the failure. One call is one channel result, however many recipients it has.
//
// Waiting longer than ReminderEmailOptions.Timeout is a failure. The send goes on in its own
// goroutine, which may stay blocked on the server for as long as the connection lives, and
// the email may in fact have gone out: a timeout says the server did not answer in time, not
// that nothing was sent.
func SendReminderEmail(recipients []string, subject, html string) *common.Message {
	sent := make(chan error, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				sent <- fmt.Errorf("panic: %v", recovered)
			}
		}()
		sent <- ReminderEmailOptions.Send(subject, strings.Join(recipients, ";"), html)
	}()

	select {
	case err := <-sent:
		if err == nil {
			return nil
		}
		// common.SendEmail answers a missing or wrong configuration with a common.Message,
		// which already is a key the console translates; anything else is the mail stack's
		// own error text.
		var message *common.Message
		if errors.As(err, &message) {
			return message
		}
		common.SysError(common.LogText("bill reminder email could not be sent: %v", err))
		return common.NewMessage("The email could not be sent: {{detail}}", map[string]any{"detail": err.Error()})
	case <-time.After(ReminderEmailOptions.Timeout):
		return common.NewMessage("The email server did not answer in time")
	}
}
