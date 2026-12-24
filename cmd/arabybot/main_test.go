package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	arabybot "github.com/arabybot/arabybot-go"
)

type fake struct {
	key       string
	templates []arabybot.Template
	texts     []arabybot.Text
	answer    func(phone string) (*arabybot.Sent, error)
}

func (f *fake) Me(context.Context) (*arabybot.Account, error) {
	if f.key == "abk_wrong" {
		return nil, &arabybot.Error{Code: "INVALID_KEY", Message: "The key is wrong.", Status: 401}
	}

	return &arabybot.Account{Key: "Server"}, nil
}

func (f *fake) Templates(context.Context, string) ([]arabybot.TemplateInfo, error) {
	return []arabybot.TemplateInfo{
		{Name: "backup_done", Language: "en", Category: "UTILITY", Status: "APPROVED", Body: "Backup of {{1}} finished\nin {{2}}"},
		{Name: "waiting", Language: "ar", Category: "UTILITY", Status: "PENDING", Body: "…"},
	}, nil
}

func (f *fake) SendTemplate(_ context.Context, t arabybot.Template) (*arabybot.Sent, error) {
	f.templates = append(f.templates, t)

	return f.reply(t.To)
}

func (f *fake) SendText(_ context.Context, t arabybot.Text) (*arabybot.Sent, error) {
	f.texts = append(f.texts, t)

	return f.reply(t.To)
}

func (f *fake) Message(_ context.Context, id int64) (*arabybot.Message, error) {
	return &arabybot.Message{ID: id, To: "201001234567", Status: "read", UpdatedAt: "2026-12-24 18:00:00"}, nil
}

func (f *fake) reply(phone string) (*arabybot.Sent, error) {
	if f.answer != nil {
		return f.answer(phone)
	}

	return &arabybot.Sent{ID: 7, Status: "accepted", To: phone}, nil
}

func try(t *testing.T, f *fake, input string, args ...string) (int, string, string) {
	t.Helper()
	var out, err bytes.Buffer
	p := &program{
		in: strings.NewReader(input), out: &out, err: &err,
		keyFile: filepath.Join(t.TempDir(), "arabybot", "send-key"), envKey: "abk_test",
		connect: func(key string) api {
			f.key = key

			return f
		},
	}

	return p.run(context.Background(), args), out.String(), err.String()
}

func TestSendsATemplate(t *testing.T) {
	f := &fake{}
	code, out, err := try(t, f, "", "send", "-to", "+20 100 123-4567", "-template", "backup_done", "-lang", "en", "-var", "web 1", "-var", "03:12", "-ref", "night")
	want := arabybot.Template{To: "201001234567", Name: "backup_done", Language: "en", Variables: []string{"web 1", "03:12"}, Reference: "night"}
	if code != done || len(f.templates) != 1 || !reflect.DeepEqual(f.templates[0], want) {
		t.Fatalf("code %d, sent %+v, said %s", code, f.templates, err)
	}
	if out != "201001234567  accepted  7\n" {
		t.Errorf("printed %q", out)
	}
}

func TestNamedValues(t *testing.T) {
	f := &fake{}
	if code, _, err := try(t, f, "", "send", "-to", "966501234567", "-template", "x", "-named", "-var", "name=Sara=S", "-var", "total=5"); code != done {
		t.Fatal(code, err)
	}
	if want := map[string]string{"name": "Sara=S", "total": "5"}; !reflect.DeepEqual(f.templates[0].Named, want) {
		t.Errorf("sent %v", f.templates[0].Named)
	}
	if code, _, _ := try(t, f, "", "send", "-to", "966501234567", "-template", "x", "-named", "-var", "Sara"); code != wrongCommand {
		t.Errorf("a value without a name left with %d", code)
	}
}

func TestReadsATextFromAPipe(t *testing.T) {
	f := &fake{}
	code, _, err := try(t, f, "disk 91%\non web-1\n", "send", "-to", "201001234567", "-text", "-", "-json")
	if code != done || len(f.texts) != 1 || f.texts[0].Body != "disk 91%\non web-1" {
		t.Fatalf("code %d, sent %+v, said %s", code, f.texts, err)
	}
	if code, _, _ := try(t, f, "\n", "send", "-to", "201001234567", "-text", "-"); code != wrongCommand {
		t.Errorf("an empty pipe left with %d", code)
	}
}

func TestSeveralPhones(t *testing.T) {
	busy := &arabybot.Error{Code: "RATE_LIMITED", Message: "Too many.", Status: 429}
	f := &fake{answer: func(phone string) (*arabybot.Sent, error) {
		if phone == "966501234567" {
			return nil, busy
		}

		return &arabybot.Sent{ID: 8, Status: "queued"}, nil
	}}
	code, out, err := try(t, f, "", "send", "-to", "966501234567", "-to", "201001234567", "-template", "x", "-ref", "a")
	if code != tryLater || !strings.Contains(out, "201001234567  queued  8") || !strings.Contains(err, "966501234567") {
		t.Errorf("code %d\n%s\n%s", code, out, err)
	}
	if f.templates[0].Reference == f.templates[1].Reference {
		t.Error("two phones share a reference, so the second would never be sent")
	}
}

func TestExitCodes(t *testing.T) {
	refusal := &fake{answer: func(string) (*arabybot.Sent, error) {
		return nil, &arabybot.Error{Code: "TEMPLATE_NOT_APPROVED", Message: "Not approved.", Status: 422}
	}}
	lost := &fake{answer: func(string) (*arabybot.Sent, error) { return nil, errors.New("no answer") }}
	for name, c := range map[string]struct {
		f    *fake
		args string
		want int
	}{
		"nothing":          {&fake{}, "", wrongCommand},
		"unknown command":  {&fake{}, "sned", wrongCommand},
		"nobody":           {&fake{}, "send -template x", wrongCommand},
		"no message":       {&fake{}, "send -to 201001234567", wrongCommand},
		"both kinds":       {&fake{}, "send -to 201001234567 -template x -text y", wrongCommand},
		"stray word":       {&fake{}, "send -to 201001234567 -template x hello", wrongCommand},
		"no country code":  {&fake{}, "send -to 01001234567 -template x", wrongCommand},
		"unknown option":   {&fake{}, "send -too 201001234567", wrongCommand},
		"refused":          {refusal, "send -to 201001234567 -template x", refused},
		"lost":             {lost, "send -to 201001234567 -template x", tryLater},
		"help":             {&fake{}, "help", done},
		"help of send":     {&fake{}, "send -h", done},
		"version":          {&fake{}, "version", done},
		"status":           {&fake{}, "status 7", done},
		"status of a word": {&fake{}, "status seven", wrongCommand},
	} {
		if code, _, err := try(t, c.f, "", strings.Fields(c.args)...); code != c.want {
			t.Errorf("%s: left with %d, not %d: %s", name, code, c.want, err)
		}
	}
}

func TestTemplatesShowOnlyWhatCanBeSent(t *testing.T) {
	_, out, _ := try(t, &fake{}, "", "templates")
	if !strings.Contains(out, "backup_done  en  utility  approved\n    Backup of {{1}} finished\n    in {{2}}") || strings.Contains(out, "waiting") {
		t.Errorf("printed %q", out)
	}
	if _, out, _ = try(t, &fake{}, "", "templates", "-all"); !strings.Contains(out, "waiting") {
		t.Errorf("-all printed %q", out)
	}
}

func TestLoginKeepsAWorkingKeyOnly(t *testing.T) {
	f := &fake{}
	var out, err bytes.Buffer
	p := &program{out: &out, err: &err, keyFile: filepath.Join(t.TempDir(), "a", "send-key"), connect: func(key string) api {
		f.key = key

		return f
	}}
	for input, want := range map[string]int{"abk_wrong\n": refused, "password\n": wrongCommand, "": wrongCommand} {
		p.in = strings.NewReader(input)
		if code := p.run(context.Background(), []string{"login"}); code != want {
			t.Errorf("%q left with %d, not %d", input, code, want)
		}
		if _, missing := os.Stat(p.keyFile); missing == nil {
			t.Fatalf("%q was kept", input)
		}
	}

	p.in = strings.NewReader(" abk_good \n")
	if code := p.run(context.Background(), []string{"login"}); code != done {
		t.Fatal(code, err.String())
	}
	info, statErr := os.Stat(p.keyFile)
	if statErr != nil || info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("the key's file: %v %v", info, statErr)
	}
	if strings.Contains(out.String()+err.String(), "abk_good") {
		t.Error("the key was printed")
	}
	f.key = ""
	if code := p.run(context.Background(), []string{"whoami"}); code != done || f.key != "abk_good" {
		t.Errorf("the kept key was not used: code %d, key %q", code, f.key)
	}
	p.envKey = "abk_env"
	if p.run(context.Background(), []string{"whoami"}); f.key != "abk_env" {
		t.Error("the environment's key does not come first")
	}
	p.envKey = ""
	p.run(context.Background(), []string{"logout"})
	if code := p.run(context.Background(), []string{"whoami"}); code != wrongCommand {
		t.Errorf("after logout it left with %d", code)
	}
}
