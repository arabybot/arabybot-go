// Command alertmanager-whatsapp receives the webhooks of Prometheus Alertmanager, and of Grafana's alerting, and sends
// each notification to WhatsApp through ArabyBot.
//
//	ARABYBOT_SEND_KEY=abk_… alertmanager-whatsapp -receiver oncall=201001234567,966501234567 -template server_alert -language en
//
// Then point a webhook_config at http://localhost:9094/oncall.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	arabybot "github.com/arabybot/arabybot-go"
)

// receivers holds -receiver name=phone,phone as often as it is given.
type receivers map[string][]string

func (r receivers) String() string { return "" }

func (r receivers) Set(value string) error {
	name, list, found := strings.Cut(value, "=")
	if !found || name == "" || strings.ContainsAny(name, "/ ") {
		return errors.New("write it as name=phone,phone")
	}
	for _, phone := range strings.Split(list, ",") {
		phone = strings.TrimPrefix(strings.TrimSpace(phone), "+")
		if len(phone) < 8 || strings.Trim(phone, "0123456789") != "" {
			return fmt.Errorf("%q is not a phone number with its country code", phone)
		}
		r[name] = append(r[name], phone)
	}

	return nil
}

func main() {
	to := receivers{}
	flag.Var(to, "receiver", "`name=phone,phone`: who gets what is posted to /name (repeat it for more receivers)")
	listen := flag.String("listen", "127.0.0.1:9094", "the address to listen on")
	template := flag.String("template", "", "an approved template with two variables, the title and the details; without it a free text is sent, which WhatsApp delivers only within 24 hours of that person's last message to your number")
	language := flag.String("language", "", "the template's language, such as en or ar")
	from := flag.String("from", "", "the WhatsApp number to send from, when your key can send from more than one")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Sends Alertmanager and Grafana alerts to WhatsApp through ArabyBot (https://arabybot.com/integrations/prometheus).\n\nEnvironment:\n  ARABYBOT_SEND_KEY  the send key from Developer tools in the ArabyBot dashboard (required)\n  BRIDGE_TOKEN       when set, callers must send it as a bearer token\n\nFlags:")
		flag.PrintDefaults()
	}
	flag.Parse()

	key := os.Getenv("ARABYBOT_SEND_KEY")
	if key == "" || len(to) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	b := &bridge{
		client:   arabybot.New(key),
		to:       to,
		template: *template,
		language: *language,
		from:     *from,
		token:    os.Getenv("BRIDGE_TOKEN"),
		open:     map[string]attempt{},
		now:      time.Now,
		log:      log.Default(),
	}
	server := &http.Server{Addr: *listen, Handler: b, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}

	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-stop.Done()
		last, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		_ = server.Shutdown(last)
	}()

	log.Printf("listening on %s for %d receivers", *listen, len(to))
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
