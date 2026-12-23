package arabybot

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

type seen struct {
	method, uri, body string
	headers           http.Header
}

type reply struct {
	status int
	body   string
}

// record is what the server was asked, written by its goroutines and read by the test.
type record struct {
	mu   sync.Mutex
	list []seen
}

func (r *record) add(s seen) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, s)
}

func (r *record) all() []seen {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]seen(nil), r.list...)
}

// serve answers each call in turn; a zero status closes the connection without an answer.
func serve(t *testing.T, answers ...reply) (*Client, *record, *[]time.Duration) {
	t.Helper()
	calls, waits := &record{}, []time.Duration{}
	var turn sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls.add(seen{r.Method, r.URL.RequestURI(), string(body), r.Header.Clone()})
		turn.Lock()
		defer turn.Unlock()
		if len(answers) == 0 {
			t.Errorf("one call too many: %s %s", r.Method, r.URL)

			return
		}
		answer := answers[0]
		answers = answers[1:]
		if answer.status == 0 {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)

				return
			}
			connection.Close()

			return
		}
		w.WriteHeader(answer.status)
		io.WriteString(w, answer.body)
	}))
	t.Cleanup(server.Close)
	client := New("abk_test", WithOTP("ab_otp_test", "sk_otp_test"))
	client.base = server.URL
	client.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)

		return nil
	}

	return client, calls, &waits
}

func equal(t *testing.T, want, got any) {
	t.Helper()
	if want != got {
		t.Errorf("want %v, got %v", want, got)
	}
}

func none(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestATemplateGoesOutWithItsValues(t *testing.T) {
	client, calls, _ := serve(t, reply{200, `{"success":true,"id":9183,"message_id":"wamid.X","status":"accepted","to":"966501234567"}`})
	sent, err := client.SendTemplate(context.Background(), Template{To: "966501234567", Name: "order_shipped", Language: "ar", Variables: []string{"Sara", "1042"}, Reference: "order-1042"})
	none(t, err)
	equal(t, int64(9183), sent.ID)
	equal(t, "accepted", sent.Status)
	call := calls.all()[0]
	equal(t, "POST /api/v1/messages/template", call.method+" "+call.uri)
	equal(t, "Bearer abk_test", call.headers.Get("Authorization"))
	equal(t, `{"language":"ar","reference":"order-1042","template":"order_shipped","to":"966501234567","variables":["Sara","1042"]}`, call.body)
}

func TestARefusalKeepsItsCodeAndDetails(t *testing.T) {
	client, _, _ := serve(t, reply{409, `{"success":false,"error_code":"TEMPLATE_NOT_APPROVED","message":"عربي","message_en":"Still in review","template_status":"PENDING"}`})
	_, err := client.SendTemplate(context.Background(), Template{To: "1", Name: "x"})
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("want an *Error, got %v", err)
	}
	equal(t, "TEMPLATE_NOT_APPROVED", Code(err))
	equal(t, "Still in review", refusal.Message)
	equal(t, "PENDING", refusal.Details["template_status"])
	equal(t, false, refusal.Temporary())
}

func TestAnUncertainSendIsNotAnErrorAndIsNotSentAgain(t *testing.T) {
	client, calls, _ := serve(t, reply{202, `{"success":false,"error_code":"UNCERTAIN","message_en":"…","id":77}`})
	sent, err := client.SendText(context.Background(), Text{To: "1", Body: "hi", Reference: "r"})
	none(t, err)
	equal(t, true, sent.Uncertain)
	equal(t, int64(77), sent.ID)
	equal(t, 1, len(calls.all()))
}

func TestOnlyASendWithAReferenceIsTriedAgain(t *testing.T) {
	client, calls, _ := serve(t, reply{}, reply{503, `{"success":false,"error_code":"TRY_AGAIN"}`}, reply{200, `{"success":true,"id":1,"status":"accepted","duplicate":true}`})
	sent, err := client.SendText(context.Background(), Text{To: "1", Body: "hi", Reference: "r"})
	none(t, err)
	equal(t, true, sent.Duplicate)
	equal(t, 3, len(calls.all()))

	client, calls, _ = serve(t, reply{})
	if _, err := client.SendText(context.Background(), Text{To: "1", Body: "hi"}); err == nil {
		t.Error("a lost answer without a reference must be an error")
	}
	equal(t, 1, len(calls.all()))
}

func TestALimitWaitsAsLongAsItSays(t *testing.T) {
	client, _, waits := serve(t, reply{429, `{"success":false,"error_code":"RATE","retry_after":7}`}, reply{200, `{"success":true,"key":"shop","numbers":[{"number":"201","name":"Shop","default":true}]}`})
	account, err := client.Me(context.Background())
	none(t, err)
	equal(t, "Shop", account.Numbers[0].Name)
	equal(t, 7*time.Second, (*waits)[0])
}

func TestCodesAreSignedAndTheirLimitsAreLeftToTheCaller(t *testing.T) {
	client, calls, _ := serve(t,
		reply{200, `{"success":true,"request_id":"5f1c","expires_in":300}`},
		reply{422, `{"success":false,"error_code":"invalid_code","attempts_remaining":2}`},
		reply{429, `{"success":false,"error_code":"cooldown","retry_after":42}`},
		reply{200, `{"success":true,"status":"verified"}`})
	sent, err := client.SendOTP(context.Background(), OTPRequest{Phone: "201001234567", Lang: "ar"})
	none(t, err)
	equal(t, "5f1c", sent.RequestID)
	first := calls.all()[0]
	equal(t, `{"phone":"201001234567","lang":"ar"}`, first.body)
	equal(t, "ab_otp_test", first.headers.Get("X-Public-Key"))
	equal(t, "sha256="+sign("sk_otp_test", []byte(first.body)), first.headers.Get("X-Signature"))

	equal(t, "invalid_code", Code(client.VerifyOTP(context.Background(), "5f1c", "000000")))
	_, err = client.ResendOTP(context.Background(), "5f1c")
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("want an *Error, got %v", err)
	}
	equal(t, 42*time.Second, refusal.RetryAfter)
	status, err := client.OTPStatus(context.Background(), "5f1c")
	none(t, err)
	equal(t, "verified", status)
	equal(t, 4, len(calls.all()))
}

func TestNothingLeavesWithoutAKey(t *testing.T) {
	client := New("")
	if _, err := client.Me(context.Background()); err == nil {
		t.Error("a call without a send key must fail")
	}
	if err := client.VerifyOTP(context.Background(), "a", "b"); err == nil {
		t.Error("a call without a one-time code key must fail")
	}
}

func TestWebhooksAreCheckedAgainstTheRawBody(t *testing.T) {
	now := time.Unix(1766460000, 0)
	body := []byte(`{"event":"order.created"}`)
	stamp := strconv.FormatInt(now.Unix(), 10)
	headers := http.Header{}
	headers.Set("X-ArabyBot-Timestamp", stamp)
	headers.Set("X-ArabyBot-Signature", "sha256="+sign("whsec", []byte(stamp+"."), body))
	none(t, verifyStore(body, headers, "whsec", now.Add(time.Minute)))
	equal(t, ErrStale, verifyStore(body, headers, "whsec", now.Add(time.Hour)))
	equal(t, ErrSignature, verifyStore([]byte(`{}`), headers, "whsec", now))
	equal(t, ErrSignature, verifyStore(body, headers, "", now))
	equal(t, ErrSignature, VerifyStoreWebhook(body, http.Header{}, "whsec"))

	headers = http.Header{}
	headers.Set("X-ArabyBot-Signature", sign("sk", body))
	none(t, VerifyOTPWebhook(body, headers, "sk"))
	equal(t, ErrSignature, VerifyOTPWebhook(body, headers, "other"))
}
