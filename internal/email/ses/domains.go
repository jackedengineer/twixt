package ses

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"

	"github.com/jackedengineer/twixt/internal/domain"
)

// Domains is a domain.Provider backed by SES identities. SES signs a
// verified domain's mail with DKIM keys it manages; the customer publishes
// three CNAME records that point at them.
//
// It replaces an identity that already exists under a name, so the SES
// account must hold no identities other than the ones Twixt creates and
// the ones listed as reserved.
type Domains struct {
	client *sesv2.Client
	opts   Options
}

// NewDomains returns a Domains using the standard AWS configuration.
func NewDomains(ctx context.Context, opts Options) (*Domains, error) {
	s, err := New(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Domains{client: s.client, opts: opts}, nil
}

// NewDomainsFromConfig returns a Domains using cfg.
func NewDomainsFromConfig(cfg aws.Config, opts Options) *Domains {
	return &Domains{client: sesv2.NewFromConfig(cfg), opts: opts}
}

// Provision creates the identity, replacing one left by an earlier claim so
// that its records stop working.
func (d *Domains) Provision(ctx context.Context, name string) ([]domain.Record, error) {
	in := &sesv2.CreateEmailIdentityInput{
		EmailIdentity:         aws.String(name),
		DkimSigningAttributes: &types.DkimSigningAttributes{NextSigningKeyLength: types.DkimSigningKeyLengthRsa2048Bit},
	}
	if d.opts.ConfigurationSet != "" {
		in.ConfigurationSetName = aws.String(d.opts.ConfigurationSet)
	}
	out, err := d.client.CreateEmailIdentity(ctx, in)
	var exists *types.AlreadyExistsException
	if errors.As(err, &exists) {
		if err := d.Remove(ctx, name); err != nil {
			return nil, err
		}
		out, err = d.client.CreateEmailIdentity(ctx, in)
	}
	if err != nil {
		return nil, plain(err)
	}
	if out.DkimAttributes == nil || len(out.DkimAttributes.Tokens) == 0 {
		return nil, errors.New("ses: identity created without DKIM tokens")
	}
	records := make([]domain.Record, len(out.DkimAttributes.Tokens))
	for i, token := range out.DkimAttributes.Tokens {
		records[i] = domain.Record{Type: "CNAME", Name: token + "._domainkey." + name, Value: token + ".dkim.amazonses.com"}
	}
	return records, nil
}

// Check reports whether SES has found the domain's DKIM records.
func (d *Domains) Check(ctx context.Context, name string) (string, error) {
	out, err := d.client.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(name)})
	var missing *types.NotFoundException
	if errors.As(err, &missing) {
		return domain.StatusFailed, nil
	}
	if err != nil {
		return "", plain(err)
	}
	if out.DkimAttributes == nil {
		return domain.StatusPending, nil
	}
	switch out.DkimAttributes.Status {
	case types.DkimStatusSuccess:
		return domain.StatusVerified, nil
	case types.DkimStatusFailed:
		return domain.StatusFailed, nil
	default:
		// Not started, pending, or a temporary failure SES will retry.
		return domain.StatusPending, nil
	}
}

// Remove deletes the identity.
func (d *Domains) Remove(ctx context.Context, name string) error {
	_, err := d.client.DeleteEmailIdentity(ctx, &sesv2.DeleteEmailIdentityInput{EmailIdentity: aws.String(name)})
	var missing *types.NotFoundException
	if err == nil || errors.As(err, &missing) {
		return nil
	}
	return plain(err)
}

// plain reduces an SES error to its code. SES's own message can quote the
// identity, and with it a customer's domain.
func plain(err error) error {
	var api smithy.APIError
	if errors.As(err, &api) {
		return errors.New("ses: " + api.ErrorCode())
	}
	return errors.New("ses: request did not complete")
}
