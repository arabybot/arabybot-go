package main

import (
	"fmt"
	"sort"
	"strings"
)

const (
	// WhatsApp's own limits are 4096 characters for a text and 1024 for a template's whole body, variables included.
	textMax    = 4000
	titleMax   = 120
	detailsMax = 600
	perMessage = 10
)

// title is "[FIRING:2] InstanceDown job=node", the shape Alertmanager's other receivers use.
func (n notification) title() string {
	firing := 0
	for _, a := range n.Alerts {
		if a.Status != "resolved" {
			firing++
		}
	}
	mark := "[RESOLVED]"
	if n.Status != "resolved" {
		mark = fmt.Sprintf("[FIRING:%d]", firing+n.Truncated)
	}
	name := n.CommonLabels["alertname"]
	if name == "" {
		name = n.GroupLabels["alertname"]
	}
	if name == "" {
		name = "Alerts"
	}

	return cut(strings.TrimSpace(mark+" "+name+" "+labels(n.GroupLabels, "alertname")), titleMax)
}

// details is every alert on one line, for a template's variable: WhatsApp refuses line breaks there.
func (n notification) details() string { return cut(strings.Join(n.lines(), "; "), detailsMax) }

func (n notification) text() string {
	return cut(n.title()+"\n\n"+strings.Join(n.lines(), "\n"), textMax)
}

func (n notification) lines() []string {
	lines := []string{}
	for i, a := range n.Alerts {
		if i == perMessage {
			lines = append(lines, fmt.Sprintf("and %d more", len(n.Alerts)-perMessage+n.Truncated))

			break
		}
		lines = append(lines, a.line(n.Status))
	}

	return lines
}

// line is what the rule's author wrote about the alert, or its labels when nothing was written.
func (a alert) line(group string) string {
	words := ""
	for _, name := range []string{"summary", "description", "message"} {
		if words = strings.Join(strings.Fields(a.Annotations[name]), " "); words != "" {
			break
		}
	}
	if words == "" {
		words = labels(a.Labels, "alertname")
	}
	if words == "" {
		words = a.Labels["alertname"]
	}
	if a.Status == "resolved" && group != "resolved" {
		words = "resolved: " + words
	}

	return words
}

func labels(set map[string]string, without string) string {
	names := make([]string, 0, len(set))
	for name := range set {
		if name != without {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+set[name])
	}

	return strings.Join(pairs, " ")
}

func cut(s string, max int) string {
	letters := []rune(s)
	if len(letters) <= max {
		return s
	}

	return strings.TrimSpace(string(letters[:max-1])) + "…"
}
