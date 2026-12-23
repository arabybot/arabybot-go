package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	arabybot "github.com/arabybot/arabybot-go"
)

const firing = `{"version":"4","status":"firing","groupKey":"{}:{alertname=\"InstanceDown\"}","groupLabels":{"alertname":"InstanceDown","job":"node"},
"commonLabels":{"alertname":"InstanceDown","job":"node"},"truncatedAlerts":0,"alerts":[
{"status":"firing","labels":{"alertname":"InstanceDown","instance":"web1"},"annotations":{"summary":"web1 has been\n down for 5 minutes"},"startsAt":"2026-12-23T03:00:00Z","fingerprint":"a1"},
{"status":"firing","labels":{"alertname":"InstanceDown","instance":"web2"},"annotations":{},"startsAt":"2026-12-23T03:01:00Z","fingerprint":"a2"},
{"status":"resolved","labels":{"alertname":"InstanceDown","instance":"web3"},"annotations":{"description":"web3 is back"},"startsAt":"2026-12-23T03:02:00Z","fingerprint":"a3"}]}`

type fake struct {
	texts     []arabybot.Text
	templates []arabybot.Template
	refuse    map[string]error
}

func (f *fake) SendText(_ context.Context, t arabybot.Text) (*arabybot.Sent, error) {
	f.texts = append(f.texts, t)
	if err := f.refuse[t.To]; err != nil {
		return nil, err
	}

	return &arabybot.Sent{ID: 1, Status: "accepted"}, nil
}

func (f *fake) SendTemplate(_ context.Context, t arabybot.Template) (*arabybot.Sent, error) {
	f.templates = append(f.templates, t)

	return &arabybot.Sent{ID: 2, Status: "queued"}, nil
}

func start(t *testing.T) (*bridge, *fake) {
	t.Helper()
	to := receivers{}
	if err := to.Set("oncall=+201001234567, 966501234567"); err != nil {
		t.Fatal(err)
	}
	f := &fake{refuse: map[string]error{}}

	return &bridge{client: f, to: to, open: map[string]attempt{}, now: time.Now, log: log.New(io.Discard, "", 0)}, f
}

func post(b *bridge, path, body string) int {
	w := httptest.NewRecorder()
	b.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))

	return w.Code
}

func equal(t *testing.T, want, got any) {
	t.Helper()
	if want != got {
		t.Errorf("want %q, got %q", want, got)
	}
}

func TestAnAlertReachesEveryPhoneOfItsReceiver(t *testing.T) {
	b, f := start(t)
	equal(t, http.StatusNoContent, post(b, "/oncall", firing))
	equal(t, 2, len(f.texts))
	equal(t, "201001234567", f.texts[0].To)
	equal(t, "[FIRING:2] InstanceDown job=node\n\nweb1 has been down for 5 minutes\ninstance=web2\nresolved: web3 is back", f.texts[0].Body)
}

func TestATemplateGetsTheTitleAndOneLineOfDetails(t *testing.T) {
	b, f := start(t)
	b.template, b.language = "server_alert", "en"
	equal(t, http.StatusNoContent, post(b, "/oncall", firing))
	equal(t, "server_alert", f.templates[0].Name)
	equal(t, "[FIRING:2] InstanceDown job=node", f.templates[0].Variables[0])
	equal(t, "web1 has been down for 5 minutes; instance=web2; resolved: web3 is back", f.templates[0].Variables[1])
}

func TestARetryKeepsItsReferenceAndAReminderGetsANewOne(t *testing.T) {
	b, f := start(t)
	f.refuse["966501234567"] = &arabybot.Error{Code: "TRY_AGAIN", Status: http.StatusServiceUnavailable}
	equal(t, http.StatusServiceUnavailable, post(b, "/oncall", firing))
	delete(f.refuse, "966501234567")
	equal(t, http.StatusNoContent, post(b, "/oncall", firing))
	equal(t, f.texts[0].Reference, f.texts[2].Reference)
	equal(t, f.texts[1].Reference, f.texts[3].Reference)
	if f.texts[0].Reference == f.texts[1].Reference {
		t.Error("two phones must not share a reference")
	}
	equal(t, http.StatusNoContent, post(b, "/oncall", firing))
	if f.texts[4].Reference == f.texts[0].Reference {
		t.Error("the reminder hours later is a new message")
	}
}

func TestAPermanentRefusalIsNotRepeated(t *testing.T) {
	b, f := start(t)
	f.refuse["966501234567"] = &arabybot.Error{Code: "BAD_PHONE", Status: http.StatusUnprocessableEntity}
	equal(t, http.StatusUnprocessableEntity, post(b, "/oncall", firing))
}

func TestStrangersAndMistakesAreTurnedAway(t *testing.T) {
	b, f := start(t)
	equal(t, http.StatusNotFound, post(b, "/someone", firing))
	equal(t, http.StatusBadRequest, post(b, "/oncall", `{"hello":1}`))
	equal(t, http.StatusNoContent, post(b, "/healthz", ""))
	b.token = "secret"
	equal(t, http.StatusUnauthorized, post(b, "/oncall", firing))
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/oncall", strings.NewReader(firing))
	r.Header.Set("Authorization", "Bearer secret")
	b.ServeHTTP(w, r)
	equal(t, http.StatusNoContent, w.Code)
	equal(t, 2, len(f.texts))
}

func TestReceiversAreReadStrictly(t *testing.T) {
	for _, wrong := range []string{"oncall", "=201001234567", "a b=201001234567", "oncall=abc", "oncall=", "oncall=0100"} {
		if err := (receivers{}).Set(wrong); err == nil {
			t.Errorf("%q must be refused", wrong)
		}
	}
}
