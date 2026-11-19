package main

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const maxFaultSummaryRunes = 160

// Use the sample saved with the event, never the currently running Pod. A
// workload may already have restarted by the time its notification is sent.
func committedEventText(current map[string]interface{}) string {
	line := fmt.Sprintf("规则=%s，级别=%s，类别=%s，次数=%v",
		fieldText(current, "rule"), fieldText(current, "severity"),
		fieldText(current, "category"), current["occurrences"])
	var sample map[string]interface{}
	if samples, ok := current["samples"].([]interface{}); ok && len(samples) > 0 {
		sample, _ = samples[0].(map[string]interface{})
	}
	if fieldText(current, "rule") == "python-traceback" {
		line += "\n检测到 Python 异常，请查看完整日志。"
	} else if message := shortFaultSummary(fieldText(sample, "message")); message != "" {
		line += "\n" + message
	}
	if pod := fieldText(sample, "pod"); pod != "" {
		line += "\n出错 Pod：" + pod
	}
	if uid := fieldText(sample, "podUid"); uid != "" {
		line += "\nPod UID：" + uid
	}
	if node := fieldText(sample, "node"); node != "" {
		line += "\n节点：" + node
	}
	when := fieldText(sample, "eventTime")
	if when == "" {
		when = fieldText(current, "firstSeen")
	}
	if when != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, when); err == nil {
			when = parsed.In(time.FixedZone("UTC+8", 8*60*60)).Format("2006-01-02 15:04:05 -07:00")
		}
		line += "\n发生时间：" + when
	}
	return line
}

func fieldText(value map[string]interface{}, key string) string {
	text, _ := value[key].(string)
	return strings.Join(strings.Fields(text), " ")
}

func shortFaultSummary(message string) string {
	runes := []rune(message)
	if len(runes) > maxFaultSummaryRunes {
		return string(runes[:maxFaultSummaryRunes]) + "…"
	}
	return message
}

func validateWebBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("PRIMUS_SAFE_WEB_BASE_URL must be an http(s) site URL without credentials, query or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func workloadDetailsURL(base string, sub *unstructured.Unstructured) string {
	base, err := validateWebBaseURL(base)
	if err != nil || base == "" || sub == nil {
		return ""
	}
	name := nestedString(sub, "spec", "workload", "name")
	if name == "" {
		return ""
	}
	var route string
	switch strings.ToLower(nestedString(sub, "spec", "workload", "kind")) {
	case "rayjob":
		route = "/rayjob/detail"
	case "pytorchjob":
		route = "/training/detail"
	default:
		// Do not send a link to the wrong type of job for legacy subscriptions
		// that do not identify their workload kind.
		return ""
	}
	return base + route + "?" + url.Values{"id": {name}}.Encode()
}

func (c *controller) appendWorkloadLink(sub *unstructured.Unstructured, text string) string {
	if link := workloadDetailsURL(c.webBaseURL, sub); link != "" {
		return text + "\n\n训练详情 / 日志入口：" + link
	}
	return text
}
