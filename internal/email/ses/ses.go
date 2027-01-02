// Package ses sends email through Amazon SES.
package ses

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"

	"github.com/jackedengineer/twixt/internal/email"
)

// Options configures the sender.
type Options struct {
	// ConfigurationSet, when set, is attached to every message so SES
	// reports what happens to it.
	ConfigurationSet string
	// SendRate is the most messages to hand to SES in a second: the
	// account's maximum send rate. Zero means no limit.
	SendRate float64
}

// Sender is an email.Sender backed by SES.
type Sender struct {
	client *sesv2.Client
	opts   Options
	pace   *pacer
}

// New returns a Sender using the standard AWS configuration: the region
// from AWS_REGION and credentials from the environment or the instance's
// role.
func New(ctx context.Context, opts Options) (*Sender, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, errors.New("ses: could not load AWS configuration")
	}
	if cfg.Region == "" {
		return nil, errors.New("ses: AWS_REGION is not set")
	}
	return NewFromConfig(cfg, opts), nil
}

// NewFromConfig returns a Sender using cfg.
func NewFromConfig(cfg aws.Config, opts Options) *Sender {
	return &Sender{client: sesv2.NewFromConfig(cfg), opts: opts, pace: newPacer(opts.SendRate)}
}

const utf8 = "UTF-8"

// TagEmailID is the message tag that carries the Twixt id of an email.
const TagEmailID = "twixt_email_id"

// Send hands m to SES, once it is this message's turn under the send rate.
func (s *Sender) Send(ctx context.Context, m email.Message) (string, error) {
	if err := s.pace.wait(ctx); err != nil {
		return "", errors.New("ses: gave up waiting for a turn to send")
	}
	body := &types.Body{}
	if m.HTML != "" {
		body.Html = &types.Content{Data: aws.String(m.HTML), Charset: aws.String(utf8)}
	}
	if m.Text != "" {
		body.Text = &types.Content{Data: aws.String(m.Text), Charset: aws.String(utf8)}
	}
	msg := &types.Message{Subject: &types.Content{Data: aws.String(m.Subject), Charset: aws.String(utf8)}, Body: body}
	for name, value := range m.Headers {
		msg.Headers = append(msg.Headers, types.MessageHeader{Name: aws.String(name), Value: aws.String(value)})
	}
	in := &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(m.From),
		Destination:      &types.Destination{ToAddresses: m.To, CcAddresses: m.Cc, BccAddresses: m.Bcc},
		ReplyToAddresses: m.ReplyTo,
		Content:          &types.EmailContent{Simple: msg},
		// Comes back on every delivery, bounce and complaint notification,
		// tying it to the Twixt email.
		EmailTags: []types.MessageTag{{Name: aws.String(TagEmailID), Value: aws.String(m.ID)}},
	}
	if s.opts.ConfigurationSet != "" {
		in.ConfigurationSetName = aws.String(s.opts.ConfigurationSet)
	}
	out, err := s.client.SendEmail(ctx, in)
	if err != nil {
		return "", classify(err)
	}
	return aws.ToString(out.MessageId), nil
}

// classify turns an SES error into the email package's terms. What it
// returns never includes SES's message, which can quote email addresses.
func classify(err error) error {
	var (
		rejected    *types.MessageRejected
		notVerified *types.MailFromDomainNotVerifiedException
		bad         *types.BadRequestException
		api         smithy.APIError
	)
	switch {
	case errors.As(err, &notVerified):
		return &email.RejectedError{Reason: email.ReasonSenderNotVerified}
	case errors.As(err, &rejected):
		if strings.Contains(strings.ToLower(rejected.ErrorMessage()), "not verified") {
			return &email.RejectedError{Reason: email.ReasonSenderNotVerified}
		}
		return &email.RejectedError{Reason: email.ReasonRejected}
	case errors.As(err, &bad):
		return &email.RejectedError{Reason: email.ReasonRejected}
	case errors.As(err, &api):
		// Throttling, a paused account and the like: ours to fix, and worth
		// trying again.
		return errors.New("ses: " + api.ErrorCode())
	}
	return errors.New("ses: request did not complete")
}
