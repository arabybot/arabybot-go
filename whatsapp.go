package arabybot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// Template is an approved WhatsApp template with its values, for one phone.
type Template struct {
	// To is the phone with its country code, such as "966501234567".
	To string
	// Name is the template's name, as it is in your WhatsApp account.
	Name string
	// Language is the template's language, such as "ar" or "en".
	Language string
	// Variables fills the body's {{1}}, {{2}}… in order. For a template with named variables use Named instead.
	Variables []string
	// Named fills a body whose variables have names.
	Named map[string]string
	// Header is the link of the header's picture, video or document, or the text of its variable.
	Header string
	// Buttons holds the value of each button that needs one, in order.
	Buttons []string
	// From chooses the number to send from, when the key can send from more than one.
	From string
	// Reference is your own id for this message, up to 100 characters. The same reference is never sent twice, and with
	// one the client can safely try again after a lost answer.
	Reference string
}

// Text is a free message. WhatsApp delivers it only within 24 hours of the person's last message to your number.
type Text struct {
	To        string
	Body      string
	From      string
	Reference string
}

// Sent is the answer to a message that was taken.
type Sent struct {
	ID int64 `json:"id"`
	// Status is "accepted" when WhatsApp took the message, or "queued" when it waits for its turn and goes out by itself.
	Status string `json:"status"`
	To     string `json:"to"`
	// Duplicate is true when this reference was sent before: nothing new went out, and this is the first message.
	Duplicate bool `json:"duplicate"`
	// Uncertain is true when WhatsApp stopped answering after the message left. It may have arrived: read its status
	// with Message, and do not send it again.
	Uncertain bool `json:"-"`
}

// Message says where a message is.
type Message struct {
	ID        int64  `json:"id"`
	To        string `json:"to"`
	Status    string `json:"status"` // queued, accepted, sent, delivered, read, failed or unknown
	Reference string `json:"reference"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// Error is set on a failed message.
	Error *struct {
		MetaCode    string `json:"meta_code"`
		Message     string `json:"message"`
		MetaMessage string `json:"meta_message"`
	} `json:"error"`
}

// Account is what a send key belongs to.
type Account struct {
	Key     string `json:"key"`
	Numbers []struct {
		Number  string `json:"number"`
		Name    string `json:"name"`
		Default bool   `json:"default"`
	} `json:"numbers"`
}

// TemplateInfo is one of the account's templates.
type TemplateInfo struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Category string `json:"category"`
	Status   string `json:"status"`
	Body     string `json:"body"`
	// Example is a ready request body for this template.
	Example json.RawMessage `json:"example"`
}

// Me returns the key's name and the WhatsApp numbers it can send from.
func (c *Client) Me(ctx context.Context) (*Account, error) {
	var account Account

	return result(&account, c.call(ctx, request{method: http.MethodGet, path: "/api/v1/me", again: true, auth: c.sendAuth}, &account))
}

// Templates returns the account's templates. From may be empty.
func (c *Client) Templates(ctx context.Context, from string) ([]TemplateInfo, error) {
	var answer struct {
		Templates []TemplateInfo `json:"templates"`
	}
	query := url.Values{}
	if from != "" {
		query.Set("from", from)
	}
	err := c.call(ctx, request{method: http.MethodGet, path: "/api/v1/templates", query: query, again: true, auth: c.sendAuth}, &answer)

	return answer.Templates, err
}

// SendTemplate sends an approved template.
func (c *Client) SendTemplate(ctx context.Context, t Template) (*Sent, error) {
	body := map[string]any{"to": t.To, "template": t.Name}
	put(body, "language", t.Language)
	put(body, "header", t.Header)
	put(body, "from", t.From)
	put(body, "reference", t.Reference)
	if len(t.Named) > 0 {
		body["variables"] = t.Named
	} else if len(t.Variables) > 0 {
		body["variables"] = t.Variables
	}
	if len(t.Buttons) > 0 {
		body["buttons"] = t.Buttons
	}

	return c.deliver(ctx, "/api/v1/messages/template", body, t.Reference)
}

// SendText sends a free message.
func (c *Client) SendText(ctx context.Context, t Text) (*Sent, error) {
	body := map[string]any{"to": t.To, "text": t.Body}
	put(body, "from", t.From)
	put(body, "reference", t.Reference)

	return c.deliver(ctx, "/api/v1/messages/text", body, t.Reference)
}

// Message reads where a message is.
func (c *Client) Message(ctx context.Context, id int64) (*Message, error) {
	var message Message
	path := "/api/v1/messages/" + strconv.FormatInt(id, 10)

	return result(&message, c.call(ctx, request{method: http.MethodGet, path: path, again: true, auth: c.sendAuth}, &message))
}

func (c *Client) deliver(ctx context.Context, path string, body map[string]any, reference string) (*Sent, error) {
	var sent Sent
	err := c.call(ctx, request{method: http.MethodPost, path: path, body: body, again: reference != "", auth: c.sendAuth}, &sent)
	var refusal *Error
	if errors.As(err, &refusal) && refusal.Status == http.StatusAccepted {
		id, _ := refusal.Details["id"].(float64)

		return &Sent{ID: int64(id), Status: "unknown", Uncertain: true}, nil
	}

	return result(&sent, err)
}

func (c *Client) sendAuth(headers http.Header, _ []byte) error {
	if c.sendKey == "" {
		return errors.New(`no send key: create one under Developer tools in the ArabyBot dashboard, it starts with "abk_"`)
	}
	headers.Set("Authorization", "Bearer "+c.sendKey)

	return nil
}

func put(body map[string]any, key, value string) {
	if value != "" {
		body[key] = value
	}
}

func result[T any](value *T, err error) (*T, error) {
	if err != nil {
		return nil, err
	}

	return value, nil
}
