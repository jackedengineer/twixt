package ses

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"

	"github.com/jackedengineer/twixt/internal/email"
)

// Events reads what SES reports about sent email: deliveries, bounces and
// complaints. SES publishes them through the configuration set to an SNS
// topic, and an SQS queue subscribed to that topic holds them until they
// are read here. A queue needs no public endpoint, and a report that
// cannot be applied yet stays on it and comes back.
type Events struct {
	client   *sqs.Client
	queueURL string
}

// NewEvents returns an Events reading queueURL with the standard AWS
// configuration.
func NewEvents(ctx context.Context, queueURL string) (*Events, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, errors.New("ses: could not load AWS configuration")
	}
	return NewEventsFromConfig(cfg, queueURL), nil
}

// NewEventsFromConfig returns an Events using cfg.
func NewEventsFromConfig(cfg aws.Config, queueURL string) *Events {
	return &Events{client: sqs.NewFromConfig(cfg), queueURL: queueURL}
}

const (
	// pollWait is how long one Poll waits for a report to arrive when the
	// queue is empty. Waiting on the queue costs one request where asking
	// again and again would cost many, and a report is read the moment it
	// arrives.
	pollWait = 10 * time.Second
	// pollBatch is the most the queue hands over at once.
	pollBatch = 10
	// pollHandlers is how many reports of a batch are applied at a time.
	pollHandlers = 4
)

// Poll reads one batch of reports, waiting a few seconds for the first if
// the queue is empty, and passes each to handle, several at a time. A
// report is removed from the queue once handle returns nil, or when the
// message is not a report at all. One handle refuses stays on the queue
// and is offered again after the queue's visibility timeout. Poll reports
// how many messages it read and the first error other than
// email.ErrNotReady.
func (e *Events) Poll(ctx context.Context, handle func(context.Context, email.Report) error) (int, error) {
	out, err := e.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl: aws.String(e.queueURL), MaxNumberOfMessages: pollBatch, WaitTimeSeconds: int32(pollWait / time.Second),
	})
	if err != nil {
		return 0, plain(err)
	}
	errs := make([]error, len(out.Messages))
	var wg sync.WaitGroup
	slots := make(chan struct{}, pollHandlers)
	for i, m := range out.Messages {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			errs[i] = e.apply(ctx, m, handle)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return len(out.Messages), err
		}
	}
	return len(out.Messages), nil
}

// apply hands one message to handle and removes it from the queue unless
// handle refused it. A report that is merely early is not an error.
func (e *Events) apply(ctx context.Context, m types.Message, handle func(context.Context, email.Report) error) error {
	if report, ok := ParseEvent([]byte(aws.ToString(m.Body))); ok {
		if err := handle(ctx, report); err != nil {
			if errors.Is(err, email.ErrNotReady) {
				return nil
			}
			return err
		}
	}
	if _, err := e.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: aws.String(e.queueURL), ReceiptHandle: m.ReceiptHandle}); err != nil {
		return plain(err)
	}
	return nil
}

type sesEvent struct {
	EventType        string `json:"eventType"`
	NotificationType string `json:"notificationType"`
	Mail             struct {
		Tags map[string][]string `json:"tags"`
	} `json:"mail"`
	Bounce struct {
		BounceType        string `json:"bounceType"`
		BounceSubType     string `json:"bounceSubType"`
		BouncedRecipients []struct {
			EmailAddress   string `json:"emailAddress"`
			DiagnosticCode string `json:"diagnosticCode"`
		} `json:"bouncedRecipients"`
	} `json:"bounce"`
	Complaint struct {
		ComplaintFeedbackType string `json:"complaintFeedbackType"`
		ComplainedRecipients  []struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"complainedRecipients"`
	} `json:"complaint"`
	Delivery struct {
		Recipients []string `json:"recipients"`
	} `json:"delivery"`
}

// ParseEvent turns a queue message into a report. It accepts the SES event
// itself or the SNS envelope around it, and reports false for anything
// that is not a delivery, bounce or complaint about a tagged message.
func ParseEvent(body []byte) (email.Report, bool) {
	var envelope struct {
		Type    string `json:"Type"`
		Message string `json:"Message"`
	}
	if json.Unmarshal(body, &envelope) == nil && envelope.Type == "Notification" {
		body = []byte(envelope.Message)
	}
	var ev sesEvent
	if json.Unmarshal(body, &ev) != nil {
		return email.Report{}, false
	}
	ids := ev.Mail.Tags[TagEmailID]
	if len(ids) == 0 {
		return email.Report{}, false
	}
	r := email.Report{EmailID: ids[0]}
	kind := ev.EventType
	if kind == "" {
		kind = ev.NotificationType
	}
	switch kind {
	case "Delivery":
		r.Type = email.EventDelivered
		for _, addr := range ev.Delivery.Recipients {
			r.Recipients = append(r.Recipients, email.Outcome{Address: addr})
		}
	case "Bounce":
		r.Type = email.EventBounced
		r.Permanent, r.BounceReason = bounce(ev.Bounce.BounceType, ev.Bounce.BounceSubType)
		for _, b := range ev.Bounce.BouncedRecipients {
			r.Recipients = append(r.Recipients, email.Outcome{Address: b.EmailAddress, SMTPResponse: b.DiagnosticCode})
		}
	case "Complaint":
		r.Type, r.ComplaintType = email.EventComplained, ev.Complaint.ComplaintFeedbackType
		for _, c := range ev.Complaint.ComplainedRecipients {
			r.Recipients = append(r.Recipients, email.Outcome{Address: c.EmailAddress})
		}
	default:
		return email.Report{}, false
	}
	return r, len(r.Recipients) > 0
}

// bounce maps SES's bounce type and subtype to whether the address is dead
// and why. Anything SES is unsure about is treated as temporary, so a
// working address is never suppressed on a guess.
func bounce(typ, sub string) (permanent bool, reason string) {
	if typ == "Permanent" {
		switch sub {
		case "NoEmail":
			return true, email.BounceMailboxNotFound
		case "Suppressed", "OnAccountSuppressionList":
			return true, email.BounceSuppressed
		}
		return true, email.BounceRejected
	}
	switch sub {
	case "MailboxFull":
		return false, email.BounceMailboxFull
	case "MessageTooLarge":
		return false, email.BounceTooLarge
	case "ContentRejected", "AttachmentRejected":
		return false, email.BounceContentRejected
	}
	return false, email.BounceTemporary
}
