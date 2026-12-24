// Command arabybot sends WhatsApp messages from the command line, from scripts and from cron, through ArabyBot.
//
//	arabybot login
//	arabybot send -to 201001234567 -template backup_done -lang en -var web-1 -var 03:12
//	arabybot status 84213
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	arabybot "github.com/arabybot/arabybot-go"
)

const help = `Send WhatsApp messages from the command line with ArabyBot.

  arabybot login                 keep the send key on this computer (it is read from the keyboard or from a pipe)
  arabybot logout                forget it
  arabybot whoami                the key's name and the WhatsApp numbers it can send from
  arabybot templates             the approved templates, with the values each one needs
  arabybot send -to PHONE …      send a template, or a text to someone who wrote in the last 24 hours
  arabybot status ID             where a message is: queued, accepted, sent, delivered, read or failed

  arabybot send -h               every option of send
  -json after a command          the answer as JSON, for scripts

The send key starts with abk_ and comes from Developer tools in the ArabyBot dashboard. ARABYBOT_SEND_KEY in the
environment is used before the one that login kept.

Exit codes: 0 done, 1 refused, 2 wrong command, 3 not reached (the same command may work in a while).
https://arabybot.com/integrations/command-line
`

const (
	done = iota
	refused
	wrongCommand
	tryLater
)

// api is what the commands need of the client.
type api interface {
	Me(context.Context) (*arabybot.Account, error)
	Templates(context.Context, string) ([]arabybot.TemplateInfo, error)
	SendTemplate(context.Context, arabybot.Template) (*arabybot.Sent, error)
	SendText(context.Context, arabybot.Text) (*arabybot.Sent, error)
	Message(context.Context, int64) (*arabybot.Message, error)
}

type program struct {
	in       io.Reader
	out, err io.Writer
	keyFile  string
	envKey   string
	connect  func(key string) api
}

// list is a flag that may be given several times.
type list []string

func (l *list) String() string { return strings.Join(*l, ", ") }

func (l *list) Set(value string) error {
	*l = append(*l, value)

	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	folder, err := os.UserConfigDir()
	if err != nil {
		folder = "."
	}
	p := &program{
		in: os.Stdin, out: os.Stdout, err: os.Stderr,
		keyFile: filepath.Join(folder, "arabybot", "send-key"),
		envKey:  os.Getenv("ARABYBOT_SEND_KEY"),
		connect: func(key string) api { return arabybot.New(key) },
	}
	os.Exit(p.run(ctx, os.Args[1:]))
}

func (p *program) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(p.err, help)

		return wrongCommand
	}
	commands := map[string]func(context.Context, []string) int{
		"login": p.login, "logout": p.logout, "whoami": p.whoami, "templates": p.templates, "send": p.send, "status": p.status,
	}
	if command, known := commands[args[0]]; known {
		return command(ctx, args[1:])
	}
	switch args[0] {
	case "help", "-h", "-help", "--help":
		fmt.Fprint(p.out, help)

		return done
	case "version", "-version", "--version":
		fmt.Fprintln(p.out, "arabybot "+arabybot.Version)

		return done
	}

	return p.wrong("there is no command %q, see arabybot help", args[0])
}

func (p *program) flags(name string) (*flag.FlagSet, *bool) {
	f := flag.NewFlagSet("arabybot "+name, flag.ContinueOnError)
	f.SetOutput(p.err)

	return f, f.Bool("json", false, "print the answer as JSON")
}

// parse returns the code to leave with, and whether to leave.
func parse(f *flag.FlagSet, args []string) (int, bool) {
	err := f.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return done, true
	}

	return wrongCommand, err != nil
}

func (p *program) wrong(format string, values ...any) int {
	fmt.Fprintf(p.err, "arabybot: "+format+"\n", values...)

	return wrongCommand
}

// failed says why, and tells a script whether to try again.
func (p *program) failed(err error) int {
	fmt.Fprintf(p.err, "arabybot: %v\n", err)
	var answer *arabybot.Error
	if errors.As(err, &answer) && !answer.Temporary() {
		return refused
	}

	return tryLater
}

func (p *program) json(value any) int {
	encoder := json.NewEncoder(p.out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return p.failed(err)
	}

	return done
}

// client opens the API with the key of the environment, or the one login kept.
func (p *program) client() (api, error) {
	key := strings.TrimSpace(p.envKey)
	if key == "" {
		content, err := os.ReadFile(p.keyFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		key = strings.TrimSpace(string(content))
	}
	if key == "" {
		return nil, errors.New("no send key yet: run arabybot login, or set ARABYBOT_SEND_KEY")
	}

	return p.connect(key), nil
}

func (p *program) login(ctx context.Context, args []string) int {
	f, asJSON := p.flags("login")
	if code, leave := parse(f, args); leave {
		return code
	}
	fmt.Fprint(p.err, "Paste the send key (Developer tools in the ArabyBot dashboard) and press Enter: ")
	line, err := bufio.NewReader(p.in).ReadString('\n')
	key := strings.TrimSpace(line)
	if err != nil && !errors.Is(err, io.EOF) {
		return p.failed(err)
	}
	if !strings.HasPrefix(key, "abk_") {
		return p.wrong("a send key starts with abk_")
	}
	account, err := p.connect(key).Me(ctx)
	if err != nil {
		return p.failed(err)
	}
	if err := keep(p.keyFile, key); err != nil {
		fmt.Fprintf(p.err, "arabybot: the key works, but it was not kept: %v\n", err)

		return refused
	}
	fmt.Fprintln(p.err, "The key works and is kept in "+p.keyFile)

	return p.show(account, *asJSON)
}

// keep writes the key where only this user can read it, also when the file was there before.
func keep(path, key string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		return err
	}

	return os.Chmod(path, 0o600)
}

func (p *program) logout(_ context.Context, args []string) int {
	f, _ := p.flags("logout")
	if code, leave := parse(f, args); leave {
		return code
	}
	if err := os.Remove(p.keyFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(p.err, "arabybot: %v\n", err)

		return refused
	}
	fmt.Fprintln(p.err, "No key is kept on this computer. To stop the key itself, revoke it in the dashboard.")

	return done
}

func (p *program) whoami(ctx context.Context, args []string) int {
	f, asJSON := p.flags("whoami")
	if code, leave := parse(f, args); leave {
		return code
	}
	client, err := p.client()
	if err != nil {
		return p.wrong("%v", err)
	}
	account, err := client.Me(ctx)
	if err != nil {
		return p.failed(err)
	}

	return p.show(account, *asJSON)
}

func (p *program) show(account *arabybot.Account, asJSON bool) int {
	if asJSON {
		return p.json(account)
	}
	fmt.Fprintln(p.out, "Key: "+account.Key)
	for _, number := range account.Numbers {
		note := ""
		if number.Default && len(account.Numbers) > 1 {
			note = "  (used when -from is not given)"
		}
		fmt.Fprintf(p.out, "%s  %s%s\n", number.Number, number.Name, note)
	}

	return done
}

func (p *program) templates(ctx context.Context, args []string) int {
	f, asJSON := p.flags("templates")
	from := f.String("from", "", "the WhatsApp `number` whose templates to list")
	all := f.Bool("all", false, "also the ones Meta has not approved")
	if code, leave := parse(f, args); leave {
		return code
	}
	client, err := p.client()
	if err != nil {
		return p.wrong("%v", err)
	}
	found, err := client.Templates(ctx, *from)
	if err != nil {
		return p.failed(err)
	}
	shown := []arabybot.TemplateInfo{}
	for _, template := range found {
		if *all || strings.EqualFold(template.Status, "approved") {
			shown = append(shown, template)
		}
	}
	if *asJSON {
		return p.json(shown)
	}
	for _, template := range shown {
		fmt.Fprintf(p.out, "%s  %s  %s  %s\n", template.Name, template.Language, strings.ToLower(template.Category), strings.ToLower(template.Status))
		for _, line := range strings.Split(strings.TrimSpace(template.Body), "\n") {
			fmt.Fprintln(p.out, "    "+line)
		}
	}
	if len(shown) == 0 {
		fmt.Fprintln(p.err, "No approved template yet. Create one under WhatsApp templates in the ArabyBot dashboard.")
	}

	return done
}

func (p *program) send(ctx context.Context, args []string) int {
	var to, variables, buttons list
	f, asJSON := p.flags("send")
	f.Var(&to, "to", "the `phone` with its country code, such as 201001234567 (repeat it for a few phones)")
	template := f.String("template", "", "the `name` of an approved template; WhatsApp delivers it at any hour")
	language := f.String("lang", "", "the template's `language`, such as en or ar")
	f.Var(&variables, "var", "the next `value` of the template, in order; name=value for a template with named values")
	header := f.String("header", "", "the `link` of the template's picture, video or document, or its header text")
	f.Var(&buttons, "button", "the next button's `value`, for a template that needs one")
	text := f.String("text", "", "a free `text`, only within 24 hours of that person's last message to you; - reads it from a pipe")
	from := f.String("from", "", "the WhatsApp `number` to send from, when the key has more than one")
	reference := f.String("ref", "", "your own `id` for this message: the same id is never sent twice to the same phone")
	named := f.Bool("named", false, "the -var values are name=value")
	if code, leave := parse(f, args); leave {
		return code
	}
	if f.NArg() > 0 {
		return p.wrong("%q belongs to no option; put a value with spaces between quotes", f.Arg(0))
	}
	if len(to) == 0 {
		return p.wrong("who gets it? add -to with the phone and its country code")
	}
	if (*template == "") == (*text == "") {
		return p.wrong("add either -template or -text")
	}
	for i, phone := range to {
		clean, err := phoneNumber(phone)
		if err != nil {
			return p.wrong("%v", err)
		}
		to[i] = clean
	}
	body := *text
	if body == "-" {
		content, err := io.ReadAll(io.LimitReader(p.in, 64<<10))
		if err != nil {
			return p.failed(err)
		}
		body = strings.TrimSpace(string(content))
		if body == "" {
			return p.wrong("nothing came through the pipe")
		}
	}
	message := arabybot.Template{Name: *template, Language: *language, Header: *header, Buttons: buttons, From: *from}
	if *named {
		message.Named = map[string]string{}
		for _, variable := range variables {
			name, value, found := strings.Cut(variable, "=")
			if !found || name == "" {
				return p.wrong("with -named, write -var name=value")
			}
			message.Named[name] = value
		}
	} else {
		message.Variables = variables
	}
	client, err := p.client()
	if err != nil {
		return p.wrong("%v", err)
	}

	code := done
	for _, phone := range to {
		own := *reference
		if own != "" && len(to) > 1 {
			own += "-" + phone
		}
		var sent *arabybot.Sent
		if *template != "" {
			message.To, message.Reference = phone, own
			sent, err = client.SendTemplate(ctx, message)
		} else {
			sent, err = client.SendText(ctx, arabybot.Text{To: phone, Body: body, From: *from, Reference: own})
		}
		if err != nil {
			fmt.Fprintf(p.err, "%s  ", phone)
			// One phone that may still be reached is what a script has to know about.
			if result := p.failed(err); result > code {
				code = result
			}

			continue
		}
		p.sent(phone, sent, *asJSON)
	}

	return code
}

func (p *program) sent(phone string, sent *arabybot.Sent, asJSON bool) {
	if asJSON {
		p.json(map[string]any{"id": sent.ID, "to": phone, "status": sent.Status, "duplicate": sent.Duplicate, "uncertain": sent.Uncertain})

		return
	}
	note := ""
	if sent.Duplicate {
		note = "  (sent before with this -ref, nothing new went out)"
	}
	if sent.Uncertain {
		note = "  (WhatsApp stopped answering, it may have arrived: read its status, do not send it again)"
	}
	fmt.Fprintf(p.out, "%s  %s  %d%s\n", phone, sent.Status, sent.ID, note)
}

func (p *program) status(ctx context.Context, args []string) int {
	f, asJSON := p.flags("status")
	if code, leave := parse(f, args); leave {
		return code
	}
	id, err := strconv.ParseInt(f.Arg(0), 10, 64)
	if f.NArg() != 1 || err != nil {
		return p.wrong("write the number that send printed: arabybot status 84213")
	}
	client, err := p.client()
	if err != nil {
		return p.wrong("%v", err)
	}
	message, err := client.Message(ctx, id)
	if err != nil {
		return p.failed(err)
	}
	if *asJSON {
		return p.json(message)
	}
	fmt.Fprintf(p.out, "%s  %s  %s\n", message.To, message.Status, message.UpdatedAt)
	if message.Error != nil {
		fmt.Fprintln(p.out, message.Error.Message)
	}

	return done
}

// phoneNumber takes the ways people write a phone, and refuses one without its country code.
func phoneNumber(written string) (string, error) {
	digits := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+", "", "\u200e", "", "\u200f", "").Replace(written)
	digits = strings.TrimPrefix(digits, "00")
	if strings.HasPrefix(digits, "0") {
		return "", fmt.Errorf("%q starts with a zero: write the country code first, such as 201001234567", written)
	}
	if len(digits) < 8 || len(digits) > 15 || strings.Trim(digits, "0123456789") != "" {
		return "", fmt.Errorf("%q is not a phone number with its country code", written)
	}

	return digits, nil
}
