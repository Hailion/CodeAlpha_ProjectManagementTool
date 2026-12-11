package email

import "context"

// VerificationSender defines the contract for sending
// email verification messages.
//
// Implementations may use Resend, SMTP, or another provider.
type VerificationSender interface {
	SendVerificationEmail(
		ctx context.Context,
		recipient string,
		firstName string,
		verificationURL string,
	) error
}
