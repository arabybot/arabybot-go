package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	arabybot "github.com/arabybot/arabybot-go"
)

const (
	maxBody = 4 << 20
	// Alertmanager repeats a failed notification within minutes. After this long, the same alerts are a new reminder.
	retryWindow = 15 * time.Minute
)

type sender interface {
	SendTemplate(context.Context, arabybot.Template) (*arabybot.Sent, error)
	SendText(context.Context, arabybot.Text) (*arabybot.Sent, error)
}

// attempt is a notification that did not reach every phone yet.
type attempt struct {
	nonce string
	at    time.Time
}

type bridge struct {
	client   sender
	to       receivers
	template string
	language string
	from     string
	token    string
	now      func() time.Time
	log      *log.Logger

	mu   sync.Mutex
	open map[string]attempt
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.Trim(r.URL.Path, "/")
	if name == "healthz" {
		w.WriteHeader(http.StatusNoContent)

		return
	}
	if b.token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.token)) != 1 {
		http.Error(w, "send the bridge's token as a bearer token", http.StatusUnauthorized)

		return
	}
	phones, known := b.to[name]
	if !known {
		http.Error(w, "no receiver with this name", http.StatusNotFound)

		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "post an Alertmanager webhook here", http.StatusMethodNotAllowed)

		return
	}
	var n notification
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&n); err != nil || len(n.Alerts) == 0 {
		http.Error(w, "this is not an Alertmanager webhook", http.StatusBadRequest)

		return
	}

	id := name + "|" + n.id()
	nonce := b.begin(id)
	failed, again := 0, false
	for _, phone := range phones {
		sent, err := b.send(r.Context(), phone, n, reference(id, nonce, phone))
		if err == nil {
			b.log.Printf("%s: %s sent to %s as message %d (%s)", name, n.title(), hide(phone), sent.ID, sent.Status)

			continue
		}
		failed++
		again = again || temporary(err)
		b.log.Printf("%s: %s not sent to %s: %v", name, n.title(), hide(phone), err)
	}
	if failed == 0 {
		b.done(id)
		w.WriteHeader(http.StatusNoContent)

		return
	}
	if again {
		// Alertmanager repeats a notification answered with 5xx. The references make it reach only who was missed.
		http.Error(w, "some phones were not reached, try again", http.StatusServiceUnavailable)

		return
	}
	b.done(id)
	http.Error(w, "ArabyBot refused the message, see the bridge's log", http.StatusUnprocessableEntity)
}

func (b *bridge) send(ctx context.Context, phone string, n notification, reference string) (*arabybot.Sent, error) {
	if b.template == "" {
		return b.client.SendText(ctx, arabybot.Text{To: phone, Body: n.text(), From: b.from, Reference: reference})
	}

	return b.client.SendTemplate(ctx, arabybot.Template{
		To: phone, Name: b.template, Language: b.language, Variables: []string{n.title(), n.details()}, From: b.from, Reference: reference,
	})
}

// begin gives the notification its nonce: the one of the last try while that try is unfinished, a new one otherwise.
func (b *bridge) begin(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for key, old := range b.open {
		if now.Sub(old.at) > retryWindow {
			delete(b.open, key)
		}
	}
	if old, retry := b.open[id]; retry {
		return old.nonce
	}
	random := make([]byte, 8)
	_, _ = rand.Read(random)
	b.open[id] = attempt{nonce: hex.EncodeToString(random), at: now}

	return b.open[id].nonce
}

func (b *bridge) done(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.open, id)
}

func reference(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))

	return "am-" + hex.EncodeToString(sum[:16])
}

// temporary tells whether Alertmanager should try again: a limit, a fault on the other side or no answer at all.
func temporary(err error) bool {
	var refusal *arabybot.Error
	if errors.As(err, &refusal) {
		return refusal.Temporary()
	}

	return true
}

// hide keeps a phone recognisable in the log without writing it out.
func hide(phone string) string {
	if len(phone) < 8 {
		return "…"
	}

	return phone[:4] + "…" + phone[len(phone)-3:]
}

// notification is Alertmanager's webhook, version 4. Grafana's webhook contact point sends the same fields.
type notification struct {
	Status       string            `json:"status"`
	GroupKey     string            `json:"groupKey"`
	GroupLabels  map[string]string `json:"groupLabels"`
	CommonLabels map[string]string `json:"commonLabels"`
	Truncated    int               `json:"truncatedAlerts"`
	Alerts       []alert           `json:"alerts"`
}

type alert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
	Fingerprint string            `json:"fingerprint"`
}

// id is the same for two webhooks about the same alerts in the same state.
func (n notification) id() string {
	marks := make([]string, 0, len(n.Alerts))
	for _, a := range n.Alerts {
		marks = append(marks, a.Status+a.Fingerprint+a.StartsAt.UTC().Format(time.RFC3339))
	}
	sort.Strings(marks)

	return n.GroupKey + "|" + n.Status + "|" + strings.Join(marks, ",")
}
