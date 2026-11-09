package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type verlGroup struct {
	key, kind string
	metrics   []map[string]interface{}
}

func hasVerlMetrics(session *unstructured.Unstructured) bool {
	metrics, _, _ := unstructured.NestedMap(session.Object, "status", "state", "metrics")
	for _, raw := range metrics {
		if m, ok := raw.(map[string]interface{}); ok && m["framework"] == "verl" {
			return true
		}
	}
	return false
}

func verlGroups(sub, session *unstructured.Unstructured, terminal bool) []verlGroup {
	metrics, _, _ := unstructured.NestedMap(session.Object, "status", "state", "metrics")
	attempt := nestedString(session, "status", "state", "currentSubmitterAttemptUid")
	groups := map[string]*verlGroup{}
	for _, raw := range metrics {
		m, ok := raw.(map[string]interface{})
		if !ok || m["framework"] != "verl" {
			continue
		}
		kind, _ := m["metricKind"].(string)
		if terminal && kind != "eval" && kind != "checkpoint" {
			continue
		}
		uid, _ := m["attemptUid"].(string)
		if m["role"] == "submitter" && !metricBelongsToAttempt(attempt, uid) {
			continue
		}
		at, _ := m["eventTime"].(string)
		if !observedAfterEnabled(sub, at) {
			continue
		}
		identity := []interface{}{kind, m["podUid"], m["containerId"], m["component"], m["process"]}
		data, _ := json.Marshal(identity)
		key := fmt.Sprintf("%x", sha256.Sum256(data))
		if groups[key] == nil {
			groups[key] = &verlGroup{key: key, kind: kind}
		}
		groups[key].metrics = append(groups[key].metrics, m)
	}
	result := []verlGroup{}
	for _, group := range groups {
		sort.Slice(group.metrics, func(i, j int) bool {
			return fmt.Sprint(group.metrics[i]["operation"]) < fmt.Sprint(group.metrics[j]["operation"])
		})
		result = append(result, *group)
	}
	sort.Slice(result, func(i, j int) bool {
		priority := map[string]int{"train": 0, "eval": 1, "checkpoint": 2, "queue_summary": 3, "queue_operation": 4, "storage_summary": 5, "storage_operation": 6}
		if priority[result[i].kind] != priority[result[j].kind] {
			return priority[result[i].kind] < priority[result[j].kind]
		}
		return result[i].key < result[j].key
	})
	return result
}

func verlGroupToken(g verlGroup) string {
	items := []interface{}{}
	for _, m := range g.metrics {
		item := map[string]interface{}{"values": m["values"], "operation": m["operation"], "checkpointPath": m["checkpointPath"]}
		// Performance samples have no training step. Distinct source records are
		// updates even if their values happen to match. Checkpoints dedupe content.
		if strings.HasPrefix(g.kind, "queue_") || strings.HasPrefix(g.kind, "storage_") {
			item["evidenceId"] = m["evidenceId"]
		}
		items = append(items, item)
	}
	data, _ := json.Marshal(items)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func verlGroupText(name string, g verlGroup) string {
	titles := map[string]string{"train": "训练指标", "eval": "评估结果", "checkpoint": "Checkpoint 保存信息", "queue_summary": "队列性能汇总", "queue_operation": "队列操作统计", "storage_summary": "存储性能汇总", "storage_operation": "存储操作统计"}
	parts := []string{"训练任务: " + name, "框架: verl", "类型: " + titles[g.kind]}
	first := g.metrics[0]
	for _, key := range []string{"pod", "component", "process"} {
		if value, ok := first[key].(string); ok && value != "" {
			parts = append(parts, key+": "+value)
		}
	}
	for _, m := range g.metrics {
		if operation, ok := m["operation"].(string); ok && operation != "" {
			parts = append(parts, "\n"+operation+":")
		}
		if at, ok := m["eventTime"].(string); ok {
			parts = append(parts, "日志时间: "+at)
		}
		if path, ok := m["checkpointPath"].(string); ok && path != "" {
			parts = append(parts, "Saving checkpoint to: "+path)
		}
		values, _, _ := unstructured.NestedMap(m, "values")
		for _, line := range sortedKV(values) {
			key := strings.SplitN(line, ":", 2)[0]
			if key == "avg_time" || key == "max_time" || key == "min_time" || key == "Total avg process time" {
				line += "s"
			}
			parts = append(parts, line)
		}
	}
	if g.kind == "checkpoint" {
		parts = append(parts, "状态: 日志记录的保存路径/耗时；尚未据此确认持久化成功。")
	}
	return strings.Join(parts, "\n")
}

func splitVerlText(text string) []string {
	const maxBytes = 2800
	parts := []string{}
	for len(text) > maxBytes {
		end := maxBytes
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		if newline := strings.LastIndexByte(text[:end], '\n'); newline > end/2 {
			end = newline + 1
		}
		parts = append(parts, text[:end])
		text = text[end:]
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

func (c *controller) sendVerlSignals(ctx context.Context, sub, session *unstructured.Unstructured, terminal bool) error {
	groups := verlGroups(sub, session, terminal)
	if len(groups) == 0 {
		return nil
	}
	scope := string(session.GetUID())
	if scope == "" {
		scope = session.GetName()
	}
	scope += "/" + nestedString(session, "status", "state", "currentSubmitterAttemptUid")
	state, _, _ := unstructured.NestedMap(sub.Object, "status", "verlDelivery")
	if state == nil || state["scope"] != scope {
		state = map[string]interface{}{"scope": scope, "groups": map[string]interface{}{}}
	}
	saved, _ := state["groups"].(map[string]interface{})
	if saved == nil {
		saved = map[string]interface{}{}
		state["groups"] = saved
	}
	// Bound persisted delivery cursors to currently retained metric sources.
	live := map[string]bool{}
	for _, g := range groups {
		live[g.key] = true
	}
	for key := range saved {
		if !live[key] {
			delete(saved, key)
		}
	}
	interval, _, _ := unstructured.NestedInt64(sub.Object, "spec", "intervalMinutes")
	if interval <= 0 {
		interval = 20
	}
	for _, g := range groups {
		token := verlGroupToken(g)
		old, _ := saved[g.key].(map[string]interface{})
		values, _, _ := unstructured.NestedMap(g.metrics[0], "values")
		step, hasStep := values["step"]
		complete := old != nil && old["complete"] == true
		if complete && old["token"] == token {
			continue
		}
		if complete && hasStep && (g.kind == "train" || g.kind == "eval") && number(step) <= number(old["step"]) {
			continue
		}
		periodic := g.kind == "train" || strings.HasPrefix(g.kind, "queue_") || strings.HasPrefix(g.kind, "storage_")
		if complete && periodic {
			if at, err := time.Parse(time.RFC3339Nano, fmt.Sprint(old["at"])); err == nil && time.Since(at) < time.Duration(interval)*time.Minute {
				continue
			}
		}
		chunks := splitVerlText(verlGroupText(nestedString(sub, "spec", "workload", "name"), g))
		start := 0
		if old != nil && old["token"] == token && !complete {
			start = int(number(old["parts"]))
		}
		for part := start; part < len(chunks); part++ {
			message := chunks[part]
			if len(chunks) > 1 {
				message = fmt.Sprintf("verl %s [%d/%d]\n%s", g.kind, part+1, len(chunks), message)
			}
			if err := c.deliver(ctx, sub, message); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "verl 通知发送失败: "+err.Error())
			}
			saved[g.key] = map[string]interface{}{"token": token, "parts": int64(part + 1), "complete": part+1 == len(chunks), "at": now()}
			if hasStep {
				saved[g.key].(map[string]interface{})["step"] = step
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{"verlDelivery": state, "lastDeliveryAt": now(), "lastDelivery": "Verl"}); err != nil {
				return err
			}
		}
	}
	return nil
}
