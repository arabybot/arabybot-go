# ArabyBot Go SDK

[![Tests](https://github.com/arabybot/arabybot-go/actions/workflows/tests.yml/badge.svg)](https://github.com/arabybot/arabybot-go/actions/workflows/tests.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/arabybot/arabybot-go.svg)](https://pkg.go.dev/github.com/arabybot/arabybot-go)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

The official Go client for [ArabyBot](https://arabybot.com), the Arabic-first platform for selling to and serving customers on WhatsApp, Messenger, Instagram and TikTok. Three things live here:

- **The client**: send approved WhatsApp templates and 24-hour texts, read where a message is, send and verify one-time codes, and check the webhooks ArabyBot signs. No dependencies, Go 1.21 or newer.
- **[`arabybot`](#from-the-command-line)**: the same from a terminal, a script or cron, without writing Go.
- **[`alertmanager-whatsapp`](#alerts-on-whatsapp)**: a small server that puts [Prometheus Alertmanager and Grafana alerts on WhatsApp](https://arabybot.com/integrations/prometheus).

```bash
go get github.com/arabybot/arabybot-go
```

## Send a WhatsApp template

```go
client := arabybot.New(os.Getenv("ARABYBOT_SEND_KEY"))

sent, err := client.SendTemplate(ctx, arabybot.Template{
	To:        "966501234567",
	Name:      "order_shipped",
	Language:  "ar",
	Variables: []string{"Sara", "1042"},
	Reference: "order-1042-shipped",
})
```

The key starts with `abk_` and comes from **Developer tools** in the [ArabyBot dashboard](https://app.arabybot.com/). Keep it on your server.

`Reference` is your own id for the message, up to 100 characters. The same reference is never sent twice: a second call returns the first message with `Duplicate` set. With a reference, the client can also try again by itself after a lost answer.

When `sent.Uncertain` is true, WhatsApp stopped answering after the message left. It may have arrived, so read its status and do not send it again.

## Texts, templates and status

```go
// Only within 24 hours of the customer's last message to your number: WhatsApp's own rule.
client.SendText(ctx, arabybot.Text{To: "201001234567", Body: "Your order is on its way."})

templates, err := client.Templates(ctx, "")  // name, language, category, status, body and a ready example
message, err := client.Message(ctx, sent.ID) // queued, accepted, sent, delivered, read or failed
account, err := client.Me(ctx)               // the key's name and the numbers it can send from
```

## One-time codes

```go
client := arabybot.New("", arabybot.WithOTP(os.Getenv("ARABYBOT_OTP_PUBLIC_KEY"), os.Getenv("ARABYBOT_OTP_SECRET")))

sent, err := client.SendOTP(ctx, arabybot.OTPRequest{Phone: "966501234567", Lang: "ar"})
err = client.VerifyOTP(ctx, sent.RequestID, "482913")
if arabybot.Code(err) == "invalid_code" {
	// wrong code: the error's Details["attempts_remaining"] says how many tries are left
}
```

A limit such as `cooldown` comes back as an error with `RetryAfter` and is never retried for you, so you can tell the person when to ask again.

The codes come from ArabyBot's shared number, without a monthly fee or a Meta account, or from your own. Prices of both, next to Twilio Verify and Meta directly: [WhatsApp OTP providers](https://arabybot.com/guides/whatsapp-otp-providers?lang=en).

## Webhooks

```go
body, _ := io.ReadAll(r.Body) // the raw body, before any parsing
if err := arabybot.VerifyStoreWebhook(body, r.Header, secret); err != nil {
	http.Error(w, "bad signature", http.StatusBadRequest)
	return
}
```

`VerifyOTPWebhook` does the same for the `otp.verified` webhook of a one-time code app.

## Errors

Every refusal is an `*arabybot.Error` with `Code`, `Message`, `Status`, `RetryAfter` and the whole answer in `Details`. Decide by the code:

| Code | Meaning |
| --- | --- |
| `INVALID_KEY` | the key is wrong or was revoked |
| `NOT_IN_PLAN` | the account's plan does not include Developer tools |
| `TEMPLATE_NOT_FOUND`, `TEMPLATE_NOT_APPROVED` | a problem with the template |
| `BAD_VALUES` | a variable, header or button value is missing or wrong |
| `OPTED_OUT` | this customer turned off marketing messages |
| `META_REFUSED` | WhatsApp refused the message, with its reason in `Details["meta_code"]` |

## From the command line

[![arabybot on the Snap Store](https://snapcraft.io/arabybot/badge.svg)](https://snapcraft.io/arabybot)

```bash
sudo snap install arabybot                                          # Ubuntu and any Linux with snap
go install github.com/arabybot/arabybot-go/cmd/arabybot@latest      # any system with Go
```

Ready binaries for Linux, macOS, Windows and FreeBSD are on the [releases page](https://github.com/arabybot/arabybot-go/releases).

```bash
arabybot login                # keeps the send key on this computer, readable by you alone
arabybot templates            # the approved templates and the values each one needs
arabybot send -to 201001234567 -template backup_done -lang en -var web-1 -var 03:12
arabybot status 84213
```

`login` reads the key from the keyboard or a pipe, never from the command itself, so it does not stay in the shell's history. `ARABYBOT_SEND_KEY` in the environment is used first. Every command takes `-json`, and `-text -` sends what comes through a pipe.

The exit code says what a script should do next: `0` done, `1` refused, `2` wrong command, `3` not reached, so the same command may work in a while. Give a message its own `-ref` and it can be tried again without arriving twice:

```bash
# at the end of a backup script
arabybot send -to 201001234567 -template backup_done -lang en -var "$(hostname)" -var "$(date +%H:%M)" -ref "backup-$(date +%F)"
```

## Alerts on WhatsApp

`alertmanager-whatsapp` receives the webhooks of [Prometheus Alertmanager](https://prometheus.io/docs/alerting/latest/configuration/#webhook_config) and of Grafana's webhook contact point, and sends each notification to the phones you choose.

```bash
go install github.com/arabybot/arabybot-go/cmd/alertmanager-whatsapp@latest
```

The [snap](https://snapcraft.io/arabybot) has it too, as `arabybot.alertmanager-whatsapp`.

Ready binaries for Linux, macOS, Windows and FreeBSD are on the [releases page](https://github.com/arabybot/arabybot-go/releases).

```bash
export ARABYBOT_SEND_KEY=abk_your_key
alertmanager-whatsapp \
  -receiver oncall=201001234567,966501234567 \
  -receiver database=201009876543 \
  -template server_alert -language en
```

In `alertmanager.yml`:

```yaml
route:
  receiver: whatsapp-oncall

receivers:
  - name: whatsapp-oncall
    webhook_configs:
      - url: http://localhost:9094/oncall
        send_resolved: true
```

In Grafana: **Alerting → Contact points → Add**, choose **Webhook** and put the same address.

**The template.** WhatsApp delivers a business message at any hour only when it uses a template Meta approved. Create one in ArabyBot under WhatsApp templates, in the *utility* category, with two variables, for example:

> Server alert: {{1}}
> Details: {{2}}
> Sent by your monitoring system.

The first variable gets the title, such as `[FIRING:2] InstanceDown job=node`, and the second gets the summary of each alert on one line. Without `-template` a free text is sent, which WhatsApp delivers only within 24 hours of that person's last message to your number.

**Good to know**

- When a phone could not be reached for a passing reason, the bridge answers `503` and Alertmanager tries again. Phones that already got the alert do not get it twice.
- It listens on `127.0.0.1:9094` unless you set `-listen`. When others can reach it, set `BRIDGE_TOKEN` and give Alertmanager the same value under `http_config.authorization.credentials`.
- `/healthz` answers `204` for your own monitoring.
- Phone numbers are shortened in the log.

## Other languages

- Node.js: [`@arabybot/sdk`](https://www.npmjs.com/package/@arabybot/sdk)
- PHP and Laravel: [`arabybot/arabybot-php`](https://packagist.org/packages/arabybot/arabybot-php)
- Python: [`arabybot`](https://pypi.org/project/arabybot/)
- n8n: [`n8n-nodes-arabybot`](https://www.npmjs.com/package/n8n-nodes-arabybot)

Docs: https://arabybot.com/developers. Support: support@arabybot.com.

<div dir="rtl">

## بالعربي

المكتبة الرسمية لعربي بوت على لغة Go: تبعت قوالب ورسائل واتساب من نظامك، وأكواد التحقق على واتساب، وتتأكد من توقيع التنبيهات. ومعاها أمر `arabybot` اللي بيبعت الرسايل من سطر الأوامر ومن الـ cron، وأداة `alertmanager-whatsapp` اللي بتوصّل تنبيهات السيرفرات من Prometheus و Grafana على واتساب للأرقام اللي تختارها.

الشرح بالعربي: https://arabybot.com/integrations/prometheus

</div>

## License

MIT
