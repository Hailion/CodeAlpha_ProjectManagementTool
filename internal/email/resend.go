package email

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/resend/resend-go/v4"
)

type ResendSender struct {
	client *resend.Client
	from   string
}

func NewResendSender(apiKey, from string) (*ResendSender, error) {
	apiKey = strings.TrimSpace(apiKey)
	from = strings.TrimSpace(from)

	if apiKey == "" {
		return nil, errors.New("Resend API key is required")
	}

	if from == "" {
		return nil, errors.New("Resend sender address is required")
	}

	return &ResendSender{
		client: resend.NewClient(apiKey),
		from:   from,
	}, nil
}

func (s *ResendSender) SendVerificationEmail(
	ctx context.Context,
	recipient string,
	firstName string,
	verificationURL string,
) error {
	if s == nil || s.client == nil {
		return errors.New("Resend sender is not initialized")
	}

	recipient = strings.TrimSpace(recipient)
	firstName = strings.TrimSpace(firstName)
	verificationURL = strings.TrimSpace(verificationURL)

	if recipient == "" {
		return errors.New("recipient email is required")
	}

	if verificationURL == "" {
		return errors.New("verification URL is required")
	}

	safeName := html.EscapeString(firstName)
	safeURL := html.EscapeString(verificationURL)

	if safeName == "" {
		safeName = "there"
	}

	params := &resend.SendEmailRequest{
		From:    s.from,
		To:      []string{recipient},
		Subject: "Verify your email address",
		Html: fmt.Sprintf(
			`<p>Hello %s,</p>
			<p>Thank you for registering.</p>
			<p>Click the link below to verify your email address:</p>
			<p><a href="%s">Verify email address</a></p>
			<p>This link expires in 30 minutes and can only be used once.</p>
			<p>If you did not create this account, you can ignore this email.</p>`,
			safeName,
			safeURL,
		),
		Text: fmt.Sprintf(
			"Hello %s,\n\n"+
				"Thank you for registering.\n\n"+
				"Verify your email address using this link:\n%s\n\n"+
				"This link expires in 30 minutes and can only be used once.\n\n"+
				"If you did not create this account, you can ignore this email.",
			firstName,
			verificationURL,
		),
	}

	_, err := s.client.Emails.SendWithContext(ctx, params)
	if err != nil {
		return fmt.Errorf("send verification email: %w", err)
	}

	return nil
}

var _ VerificationSender = (*ResendSender)(nil)
