package arabybot

import (
	"crypto/hmac"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrSignature says that a webhook was not signed with this secret. Answer it with 400 and do nothing else.
var ErrSignature = errors.New("arabybot: the webhook's signature does not match")

// ErrStale says that a store webhook is older than five minutes, or from the future.
var ErrStale = errors.New("arabybot: the webhook's time is outside the allowed five minutes")

const webhookAge = 5 * time.Minute

// VerifyStoreWebhook checks a webhook of an ArabyBot store ("order.created", "order.updated"). Pass the body exactly as
// it arrived, before any parsing.
func VerifyStoreWebhook(body []byte, headers http.Header, secret string) error {
	return verifyStore(body, headers, secret, time.Now())
}

func verifyStore(body []byte, headers http.Header, secret string, now time.Time) error {
	stamp := strings.TrimSpace(headers.Get("X-ArabyBot-Timestamp"))
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if secret == "" || err != nil || !same(headers, sign(secret, []byte(stamp+"."), body)) {
		return ErrSignature
	}
	if age := now.Sub(time.Unix(seconds, 0)); age > webhookAge || age < -webhookAge {
		return ErrStale
	}

	return nil
}

// VerifyOTPWebhook checks the "otp.verified" webhook of a one-time code app, signed with the app's secret.
func VerifyOTPWebhook(body []byte, headers http.Header, secret string) error {
	if secret == "" || !same(headers, sign(secret, body)) {
		return ErrSignature
	}

	return nil
}

func same(headers http.Header, want string) bool {
	given := strings.ToLower(strings.TrimSpace(headers.Get("X-ArabyBot-Signature")))

	return hmac.Equal([]byte(strings.TrimPrefix(given, "sha256=")), []byte(want))
}
