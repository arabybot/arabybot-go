// Package arabybot is the official Go client of ArabyBot: send approved WhatsApp templates and 24-hour texts, read where
// a message is, send and verify one-time codes over WhatsApp, and check the webhooks ArabyBot signs.
//
// The APIs are described at https://arabybot.com/developers, and the one-time codes, with every field, limit and refusal, in
// the WhatsApp OTP API guide at https://arabybot.com/guides/whatsapp-otp-api?lang=en.
package arabybot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Version is the version of this client.
const Version = "1.1.1"

const (
	baseURL     = "https://app.arabybot.com"
	callTimeout = 30 * time.Second
	maxAnswer   = 8 << 20
	maxWait     = 60 * time.Second
)

// Client calls ArabyBot's WhatsApp send API and its one-time code API. It is safe for use by several goroutines.
type Client struct {
	sendKey   string
	otpPublic string
	otpSecret string
	base      string
	retries   int
	http      *http.Client
	sleep     func(context.Context, time.Duration) error
}

// Option changes how a Client works.
type Option func(*Client)

// WithHTTPClient uses your own HTTP client.
func WithHTTPClient(c *http.Client) Option { return func(o *Client) { o.http = c } }

// WithRetries sets how many times a call is sent again after a short 429, or after a lost answer or a 502, 503 or 504
// when sending it again is safe. The default is 2.
func WithRetries(n int) Option { return func(o *Client) { o.retries = n } }

// WithOTP adds the public key ("ab_otp_…") and the secret ("sk_otp_…") of a one-time code app. With a secret, every
// request is signed, which is what the app's "Sign requests" setting asks for.
func WithOTP(publicKey, secret string) Option {
	return func(o *Client) { o.otpPublic, o.otpSecret = publicKey, secret }
}

// New makes a client. The send key starts with "abk_" and comes from Developer tools in the ArabyBot dashboard. It may
// be empty when you only use one-time codes, see WithOTP.
func New(sendKey string, options ...Option) *Client {
	c := &Client{
		sendKey: strings.TrimSpace(sendKey),
		base:    baseURL,
		retries: 2,
		http:    &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		sleep:   sleep,
	}
	for _, option := range options {
		option(c)
	}

	return c
}

// Error is a refusal of the API. Decide by Code ("TEMPLATE_NOT_APPROVED", "invalid_code", …), never by Message.
type Error struct {
	Code    string
	Message string
	Status  int
	// RetryAfter is how long ArabyBot asked you to wait, or 0.
	RetryAfter time.Duration
	// Details is the whole answer as it came: id, meta_code, problems, attempts_remaining…
	Details map[string]any
}

func (e *Error) Error() string {
	return fmt.Sprintf("arabybot: %s (%s, HTTP %d)", e.Message, e.Code, e.Status)
}

// Temporary tells whether the same call may work in a while: a limit, a busy WhatsApp or a fault on our side.
func (e *Error) Temporary() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// Code returns the code of an API error, or "" when err is something else, such as a lost connection.
func Code(err error) string {
	var refusal *Error
	if errors.As(err, &refusal) {
		return refusal.Code
	}

	return ""
}

type request struct {
	method string
	path   string
	query  url.Values
	body   any
	// again is true when the same call can be sent twice without doing anything twice
	again bool
	// once is true when a limit is the caller's to handle: "wait before asking for another code" is for the person
	once bool
	auth func(http.Header, []byte) error
}

func (c *Client) call(ctx context.Context, r request, into any) error {
	var payload []byte
	if r.body != nil {
		var err error
		if payload, err = json.Marshal(r.body); err != nil {
			return fmt.Errorf("arabybot: %w", err)
		}
	}
	address := c.base + r.path
	if len(r.query) > 0 {
		address += "?" + r.query.Encode()
	}

	auth := http.Header{}
	if err := r.auth(auth, payload); err != nil {
		return fmt.Errorf("arabybot: %w", err)
	}

	for attempt := 0; ; attempt++ {
		status, headers, text, err := c.send(ctx, r.method, address, auth, payload)
		if err != nil {
			if !r.again || attempt >= c.retries || ctx.Err() != nil {
				return fmt.Errorf("arabybot: no answer: %w", err)
			}
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return fmt.Errorf("arabybot: %w", err)
			}

			continue
		}

		refusal := read(status, headers, text, into)
		if refusal == nil {
			return nil
		}
		var answer *Error
		if !errors.As(refusal, &answer) || attempt >= c.retries {
			return refusal
		}
		wait := backoff(attempt)
		switch {
		case status == http.StatusTooManyRequests && !r.once && answer.RetryAfter <= maxWait:
			if answer.RetryAfter > 0 {
				wait = answer.RetryAfter
			}
		case r.again && (status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout):
		default:
			return refusal
		}
		if err := c.sleep(ctx, wait); err != nil {
			return refusal
		}
	}
}

func (c *Client) send(ctx context.Context, method, address string, auth http.Header, payload []byte) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	call, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	for name, values := range auth {
		call.Header[name] = values
	}
	call.Header.Set("Accept", "application/json")
	call.Header.Set("User-Agent", "arabybot-go/"+Version)
	if payload != nil {
		call.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(call)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	text, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))

	return response.StatusCode, response.Header, text, err
}

// read puts a successful answer into the caller's value and turns every other one into an *Error.
func read(status int, headers http.Header, text []byte, into any) error {
	var details map[string]any
	readable := json.Unmarshal(text, &details) == nil && details != nil
	success := status >= 200 && status < 300 && readable
	for _, key := range []string{"success", "ok"} {
		if said, present := details[key].(bool); present && !said {
			success = false
		}
	}
	if success {
		if into == nil {
			return nil
		}
		if err := json.Unmarshal(text, into); err != nil {
			return fmt.Errorf("arabybot: %w", err)
		}

		return nil
	}

	refusal := &Error{Code: "HTTP_" + strconv.Itoa(status), Message: "the answer could not be read", Status: status, Details: details}
	for _, key := range []string{"error", "error_code"} {
		if code, ok := details[key].(string); ok && code != "" {
			refusal.Code = code
		}
	}
	for _, key := range []string{"message", "message_en"} {
		if message, ok := details[key].(string); ok && message != "" {
			refusal.Message = message
		}
	}
	if seconds, ok := details["retry_after"].(float64); ok {
		refusal.RetryAfter = time.Duration(seconds) * time.Second
	} else if seconds, err := strconv.Atoi(strings.TrimSpace(headers.Get("Retry-After"))); err == nil {
		refusal.RetryAfter = time.Duration(seconds) * time.Second
	}

	return refusal
}

func backoff(attempt int) time.Duration { return 500 * time.Millisecond << attempt }

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
