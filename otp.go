package arabybot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
)

// OTPRequest asks for a one-time code over WhatsApp.
type OTPRequest struct {
	// Phone is the phone with its country code.
	Phone string `json:"phone"`
	// Lang is the message's language, "ar" or "en".
	Lang string `json:"lang,omitempty"`
	// Length is how many digits the code has. Zero keeps the app's setting.
	Length int `json:"length,omitempty"`
	// ExpirySeconds is how long the code works. Zero keeps the app's setting.
	ExpirySeconds int `json:"expiry_seconds,omitempty"`
	// Metadata comes back in the webhook when the code is verified.
	Metadata map[string]any `json:"metadata,omitempty"`
}

// OTPSent is the answer to a code that was sent. Verify against RequestID, never against the phone.
type OTPSent struct {
	RequestID string `json:"request_id"`
	ExpiresIn int    `json:"expires_in"`
	ExpiresAt string `json:"expires_at"`
}

// SendOTP sends a one-time code. A limit comes back as an *Error with RetryAfter and is never retried for you, so that
// you can tell the person when to ask again.
func (c *Client) SendOTP(ctx context.Context, r OTPRequest) (*OTPSent, error) {
	var sent OTPSent

	return result(&sent, c.otp(ctx, http.MethodPost, "/send", r, &sent))
}

// ResendOTP sends the same request's code again.
func (c *Client) ResendOTP(ctx context.Context, requestID string) (*OTPSent, error) {
	var sent OTPSent

	return result(&sent, c.otp(ctx, http.MethodPost, "/resend", map[string]string{"request_id": requestID}, &sent))
}

// VerifyOTP checks the code the person typed. It returns nil when the code is right. A wrong one is an *Error with the
// code "invalid_code", and Details["attempts_remaining"] says how many tries are left.
func (c *Client) VerifyOTP(ctx context.Context, requestID, code string) error {
	return c.otp(ctx, http.MethodPost, "/verify", map[string]string{"request_id": requestID, "code": code}, nil)
}

// OTPStatus returns pending, verified, expired, consumed or failed.
func (c *Client) OTPStatus(ctx context.Context, requestID string) (string, error) {
	var answer struct {
		Status string `json:"status"`
	}
	err := c.otp(ctx, http.MethodGet, "/status/"+url.PathEscape(requestID), nil, &answer)

	return answer.Status, err
}

func (c *Client) otp(ctx context.Context, method, path string, body, into any) error {
	return c.call(ctx, request{method: method, path: "/wa_otp_api" + path, body: body, again: method == http.MethodGet, once: true, auth: c.otpAuth}, into)
}

func (c *Client) otpAuth(headers http.Header, payload []byte) error {
	if c.otpPublic == "" {
		return errors.New(`no one-time code key: pass the app's public key with WithOTP, it starts with "ab_otp_"`)
	}
	headers.Set("X-Public-Key", c.otpPublic)
	if c.otpSecret != "" {
		headers.Set("X-Signature", "sha256="+sign(c.otpSecret, payload))
	}

	return nil
}

func sign(secret string, parts ...[]byte) string {
	sum := hmac.New(sha256.New, []byte(secret))
	for _, part := range parts {
		sum.Write(part)
	}

	return hex.EncodeToString(sum.Sum(nil))
}
