// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package monitors

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/robfig/cron/v3"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

const (
	DefaultTimeout       = 300
	ExpectedMonitorCount = 59
	MonitorIDRule        = `^[0-9]{3}$`
)

var MonitorIDRegexp = regexp.MustCompile(MonitorIDRule)
var logicalNameRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_]*$`)

type MonitorConfig struct {
	ID                  string   `json:"id"`
	Script              string   `json:"script"`
	Cronjob             string   `json:"cronjob"`
	TimeoutSecond       int      `json:"timeoutSecond,omitempty"`
	ConsecutiveCount    int      `json:"consecutiveCount,omitempty"`
	Chip                string   `json:"chip,omitempty"`
	Toggle              string   `json:"toggle,omitempty"`
	Arguments           []string `json:"arguments,omitempty"`
	ArgumentSensitivity []string `json:"argumentSensitivity,omitempty"`
	IsDebug             bool     `json:"isDebug,omitempty"`
}

// Id is retained as a read-only compatibility helper for code migrating from
// the original field spelling.
func (c *MonitorConfig) Id() string { return c.ID }

func (c *MonitorConfig) IsEnable() bool { return c.Toggle == "on" }
func (c *MonitorConfig) Disabled()      { c.Toggle = "off" }
func (c *MonitorConfig) Enabled()       { c.Toggle = "on" }

func (c *MonitorConfig) SetDefaults() {
	if c.Cronjob == "" {
		c.Cronjob = "@every 30s"
	}
	if c.TimeoutSecond <= 0 {
		c.TimeoutSecond = DefaultTimeout
	}
	if c.ConsecutiveCount <= 0 {
		c.ConsecutiveCount = 1
	}
}

func (c *MonitorConfig) Validate(scriptDir string) error {
	if !MonitorIDRegexp.MatchString(c.ID) {
		return fmt.Errorf("monitor id %q must contain exactly three digits", c.ID)
	}
	if c.Script == "" || filepath.Base(c.Script) != c.Script {
		return fmt.Errorf("monitor %s script must be a basename", c.ID)
	}
	if !strings.HasSuffix(c.Script, "_"+c.ID+".sh") {
		return fmt.Errorf("monitor %s script suffix does not match id: %s", c.ID, c.Script)
	}
	if c.Toggle != "on" && c.Toggle != "off" {
		return fmt.Errorf("monitor %s toggle must be on or off", c.ID)
	}
	if c.TimeoutSecond <= 0 || c.TimeoutSecond > 3600 {
		return fmt.Errorf("monitor %s timeout must be between 1 and 3600 seconds", c.ID)
	}
	if c.ConsecutiveCount <= 0 || c.ConsecutiveCount > 100 {
		return fmt.Errorf("monitor %s consecutiveCount must be between 1 and 100", c.ID)
	}
	if _, err := cron.ParseStandard(c.Cronjob); err != nil {
		return fmt.Errorf("monitor %s cronjob: %w", c.ID, err)
	}
	if len(c.ArgumentSensitivity) != len(c.Arguments) {
		return fmt.Errorf("monitor %s argumentSensitivity must match arguments one-for-one", c.ID)
	}
	for _, sensitivity := range c.ArgumentSensitivity {
		if sensitivity != "public" && sensitivity != "sensitive" {
			return fmt.Errorf("monitor %s argumentSensitivity must be public or sensitive", c.ID)
		}
	}
	path := filepath.Join(scriptDir, c.Script)
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("monitor %s script: %w", c.ID, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("monitor %s script is not a regular file", c.ID)
	}
	if info.Mode().Perm()&0111 == 0 && os.PathSeparator != '\\' {
		return fmt.Errorf("monitor %s script is not executable", c.ID)
	}
	return nil
}

type Policy struct {
	ID     string `json:"id"`
	Action string `json:"action,omitempty"`
	Toggle string `json:"toggle"`
}

type monitorDocument struct {
	SchemaVersion      string                   `json:"schemaVersion"`
	Revision           string                   `json:"revision"`
	ScriptPolicyDigest string                   `json:"scriptPolicyDigest"`
	Monitors           map[string]MonitorConfig `json:"monitors"`
}

type policyDocument struct {
	SchemaVersion      string            `json:"schemaVersion"`
	Revision           string            `json:"revision"`
	ScriptPolicyDigest string            `json:"scriptPolicyDigest"`
	Policies           map[string]Policy `json:"policies"`
}

type Bundle struct {
	SchemaVersion      string
	Revision           string
	ScriptPolicyDigest string
	Monitors           map[string]MonitorConfig
	Policies           map[string]Policy
	GenerationPath     string
}

func (b *Bundle) IDs() []string {
	ids := make([]string, 0, len(b.Monitors))
	for _, config := range b.Monitors {
		ids = append(ids, config.ID)
	}
	sort.Strings(ids)
	return ids
}

func (b *Bundle) Action(id string) string {
	for name, config := range b.Monitors {
		if config.ID == id {
			return b.Policies[name].Action
		}
	}
	return ""
}

// LoadBundle reads both projected documents from one immutable ConfigMap
// generation. If ..data changes during the read the whole attempt is rejected.
func LoadBundle(configDir, policyPath, scriptDir, expectedDigest string) (*Bundle, error) {
	generationDir, generationToken, projected, err := resolveGeneration(configDir)
	if err != nil {
		return nil, err
	}
	monitorPath := filepath.Join(generationDir, types.MonitorConfig)
	policyName := filepath.Base(policyPath)
	if policyName == "." || policyName == string(filepath.Separator) || policyName == "" {
		policyName = types.FaultPolicy
	}
	resolvedPolicy := filepath.Join(generationDir, policyName)
	monitorData, err := os.ReadFile(monitorPath)
	if err != nil {
		return nil, fmt.Errorf("read monitor bundle: %w", err)
	}
	policyData, err := os.ReadFile(resolvedPolicy)
	if err != nil {
		return nil, fmt.Errorf("read fault policy bundle: %w", err)
	}
	if projected {
		_, after, _, err := resolveGeneration(configDir)
		if err != nil {
			return nil, err
		}
		if after != generationToken {
			return nil, fmt.Errorf("ConfigMap generation changed during atomic bundle read")
		}
	}
	var monitors monitorDocument
	if err := strictUnmarshal(monitorData, &monitors); err != nil {
		return nil, fmt.Errorf("parse monitors.yaml: %w", err)
	}
	var policies policyDocument
	if err := strictUnmarshal(policyData, &policies); err != nil {
		return nil, fmt.Errorf("parse fault-policy.yaml: %w", err)
	}
	bundle := &Bundle{
		SchemaVersion: monitors.SchemaVersion, Revision: monitors.Revision,
		ScriptPolicyDigest: monitors.ScriptPolicyDigest, Monitors: monitors.Monitors,
		Policies: policies.Policies, GenerationPath: generationDir,
	}
	if monitors.SchemaVersion != types.ConfigSchemaV1 || policies.SchemaVersion != types.ConfigSchemaV1 {
		return nil, fmt.Errorf("unsupported config schema; expected %s", types.ConfigSchemaV1)
	}
	if monitors.Revision == "" || monitors.Revision != policies.Revision {
		return nil, fmt.Errorf("monitor and policy revisions do not match")
	}
	if monitors.ScriptPolicyDigest == "" || monitors.ScriptPolicyDigest != policies.ScriptPolicyDigest {
		return nil, fmt.Errorf("monitor and policy digests do not match")
	}
	var rawMonitors struct {
		Monitors map[string]map[string]interface{} `json:"monitors"`
	}
	var rawPolicies struct {
		Policies map[string]interface{} `json:"policies"`
	}
	if err := json.Unmarshal(monitorData, &rawMonitors); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(policyData, &rawPolicies); err != nil {
		return nil, err
	}
	for name, raw := range rawMonitors.Monitors {
		if _, present := raw["argumentSensitivity"]; !present {
			return nil, fmt.Errorf("monitor %s must explicitly declare argumentSensitivity", name)
		}
		for _, field := range []string{"timeoutSecond", "consecutiveCount"} {
			if value, present := raw[field]; present {
				number, ok := value.(float64)
				if !ok || number <= 0 {
					return nil, fmt.Errorf("monitor %s explicitly sets invalid %s", name, field)
				}
			}
		}
	}
	computedPolicyDigest, err := canonicalDigest(rawPolicies.Policies)
	if err != nil {
		return nil, err
	}
	computedRevision, err := canonicalDigest(map[string]interface{}{
		"monitors": rawMonitors.Monitors, "policies": rawPolicies.Policies,
	})
	if err != nil {
		return nil, err
	}
	if monitors.ScriptPolicyDigest != computedPolicyDigest {
		return nil, fmt.Errorf("scriptPolicyDigest does not match canonical policy content: got %s want %s", monitors.ScriptPolicyDigest, computedPolicyDigest)
	}
	if monitors.Revision != computedRevision {
		return nil, fmt.Errorf("revision does not match canonical monitor/policy content: got %s want %s", monitors.Revision, computedRevision)
	}
	if expectedDigest != "" && expectedDigest != monitors.ScriptPolicyDigest {
		return nil, fmt.Errorf("script policy digest %s does not match expected %s", monitors.ScriptPolicyDigest, expectedDigest)
	}
	if err := bundle.Validate(scriptDir); err != nil {
		return nil, err
	}
	return bundle, nil
}

func (b *Bundle) Validate(scriptDir string) error {
	if len(b.Monitors) != ExpectedMonitorCount || len(b.Policies) != ExpectedMonitorCount {
		return fmt.Errorf("bundle must contain exactly %d monitors and policies (got %d/%d)", ExpectedMonitorCount, len(b.Monitors), len(b.Policies))
	}
	ids := make(map[string]string, len(b.Monitors))
	expectedIDs := expectedMonitorIDs()
	scripts := make(map[string]string, len(b.Monitors))
	for name, config := range b.Monitors {
		if !logicalNameRegexp.MatchString(name) {
			return fmt.Errorf("invalid monitor logical name %q", name)
		}
		config.SetDefaults()
		if err := config.Validate(scriptDir); err != nil {
			return err
		}
		if prior, duplicate := ids[config.ID]; duplicate {
			return fmt.Errorf("duplicate monitor id %s in %s and %s", config.ID, prior, name)
		}
		ids[config.ID] = name
		if _, expected := expectedIDs[config.ID]; !expected {
			return fmt.Errorf("monitor %s id is outside the 59-ID HCU contract", config.ID)
		}
		if prior, duplicate := scripts[config.Script]; duplicate {
			return fmt.Errorf("duplicate script %s in %s and %s", config.Script, prior, name)
		}
		scripts[config.Script] = name
		if strings.TrimSuffix(config.Script, ".sh") != name {
			return fmt.Errorf("monitor logical name %s must match script %s", name, config.Script)
		}
		policy, ok := b.Policies[name]
		if !ok {
			return fmt.Errorf("monitor %s has no policy", name)
		}
		if policy.ID != config.ID {
			return fmt.Errorf("policy %s id does not match monitor", name)
		}
		if policy.Toggle != "on" && policy.Toggle != "off" {
			return fmt.Errorf("policy %s toggle must be on or off", name)
		}
		if policy.Action != "" && policy.Action != "taint" {
			return fmt.Errorf("policy %s action must be empty or taint", name)
		}
		if policy.Toggle != config.Toggle {
			return fmt.Errorf("monitor/policy toggle mismatch for %s", name)
		}
		b.Monitors[name] = config
	}
	for name := range b.Policies {
		if _, ok := b.Monitors[name]; !ok {
			return fmt.Errorf("policy %s has no monitor", name)
		}
	}
	if len(ids) != len(expectedIDs) {
		return fmt.Errorf("configured IDs do not exactly cover the 59-ID HCU contract")
	}
	return nil
}

func resolveGeneration(configDir string) (directory, token string, projected bool, err error) {
	dataLink := filepath.Join(configDir, "..data")
	target, readErr := os.Readlink(dataLink)
	if errorsIsNotExist(readErr) {
		absolute, absErr := filepath.Abs(configDir)
		return absolute, absolute, false, absErr
	}
	if readErr != nil {
		return "", "", false, fmt.Errorf("read ConfigMap ..data symlink: %w", readErr)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(configDir, target)
	}
	absolute, err := filepath.Abs(filepath.Clean(target))
	return absolute, absolute, true, err
}

func errorsIsNotExist(err error) bool { return err != nil && os.IsNotExist(err) }

func expectedMonitorIDs() map[string]struct{} {
	result := make(map[string]struct{}, ExpectedMonitorCount)
	for value := 1; value <= 15; value++ {
		result[fmt.Sprintf("%03d", value)] = struct{}{}
	}
	for value := 101; value <= 125; value++ {
		result[fmt.Sprintf("%03d", value)] = struct{}{}
	}
	for value := 201; value <= 210; value++ {
		result[fmt.Sprintf("%03d", value)] = struct{}{}
	}
	for value := 301; value <= 309; value++ {
		result[fmt.Sprintf("%03d", value)] = struct{}{}
	}
	return result
}

func canonicalDigest(value interface{}) (string, error) {
	var buffer bytes.Buffer
	if err := writeCanonicalJSON(&buffer, value); err != nil {
		return "", err
	}
	digest := sha256.Sum256(buffer.Bytes())
	return fmt.Sprintf("sha256:%x", digest[:]), nil
}

// ValidateIntegratedPolicyDirectory computes the same digest as
// hack/config_tool.py from the 59 script policies in a live flat ConfigMap.
// Primus-SaFE extension entries (501/502/Kubernetes conditions) are ignored.
func ValidateIntegratedPolicyDirectory(path, expectedDigest string) error {
	generationDir, token, projected, err := resolveGeneration(path)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(generationDir)
	if err != nil {
		return err
	}
	expectedIDs := expectedMonitorIDs()
	policies := make(map[string]interface{}, ExpectedMonitorCount)
	seenIDs := make(map[string]string, ExpectedMonitorCount)
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(generationDir, entry.Name()))
		if err != nil {
			return err
		}
		var policy Policy
		if err := strictUnmarshal(data, &policy); err != nil {
			return fmt.Errorf("parse live policy %s: %w", entry.Name(), err)
		}
		if _, scriptPolicy := expectedIDs[policy.ID]; !scriptPolicy {
			continue
		}
		if prior, duplicate := seenIDs[policy.ID]; duplicate {
			return fmt.Errorf("duplicate live policy id %s in %s and %s", policy.ID, prior, entry.Name())
		}
		if policy.Toggle != "on" && policy.Toggle != "off" {
			return fmt.Errorf("live policy %s has invalid toggle", entry.Name())
		}
		if policy.Action != "" && policy.Action != "taint" {
			return fmt.Errorf("live policy %s has invalid action", entry.Name())
		}
		var raw interface{}
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		policies[entry.Name()] = raw
		seenIDs[policy.ID] = entry.Name()
	}
	if len(policies) != ExpectedMonitorCount {
		return fmt.Errorf("live integrated policy has %d script entries; expected %d", len(policies), ExpectedMonitorCount)
	}
	if projected {
		_, after, _, err := resolveGeneration(path)
		if err != nil {
			return err
		}
		if after != token {
			return fmt.Errorf("live policy ConfigMap generation changed during digest calculation")
		}
	}
	digest, err := canonicalDigest(policies)
	if err != nil {
		return err
	}
	if digest != expectedDigest {
		return fmt.Errorf("live integrated policy digest %s does not match expected %s", digest, expectedDigest)
	}
	return nil
}

func strictUnmarshal(data []byte, target interface{}) error {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var parseValue func() error
	parseValue = func() error {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := make(map[string]struct{})
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return fmt.Errorf("JSON object key is not a string")
				}
				if _, duplicate := seen[key]; duplicate {
					return fmt.Errorf("duplicate JSON key %q", key)
				}
				seen[key] = struct{}{}
				if err := parseValue(); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
			return err
		case '[':
			for decoder.More() {
				if err := parseValue(); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
			return err
		default:
			return fmt.Errorf("unexpected JSON delimiter %q", delim)
		}
	}
	if err := parseValue(); err != nil {
		return err
	}
	if _, err := decoder.Token(); err == nil {
		return fmt.Errorf("multiple JSON values are not allowed")
	} else if err != io.EOF {
		return err
	}
	return nil
}

func writeCanonicalJSON(buffer *bytes.Buffer, value interface{}) error {
	switch typed := value.(type) {
	case nil:
		buffer.WriteString("null")
	case bool:
		buffer.WriteString(strconv.FormatBool(typed))
	case string:
		buffer.WriteString(strconv.QuoteToASCII(typed))
	case float64:
		buffer.WriteString(strconv.FormatFloat(typed, 'f', -1, 64))
	case []interface{}:
		buffer.WriteByte('[')
		for index, item := range typed {
			if index > 0 {
				buffer.WriteByte(',')
			}
			if err := writeCanonicalJSON(buffer, item); err != nil {
				return err
			}
		}
		buffer.WriteByte(']')
	case map[string]interface{}:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		buffer.WriteByte('{')
		for index, key := range keys {
			if index > 0 {
				buffer.WriteByte(',')
			}
			buffer.WriteString(strconv.QuoteToASCII(key))
			buffer.WriteByte(':')
			if err := writeCanonicalJSON(buffer, typed[key]); err != nil {
				return err
			}
		}
		buffer.WriteByte('}')
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var generic interface{}
		if err := json.Unmarshal(data, &generic); err != nil {
			return err
		}
		return writeCanonicalJSON(buffer, generic)
	}
	return nil
}
