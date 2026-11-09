// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package utils

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

const DefaultOutputLimit = 64 * 1024

type ExecutionResult struct {
	Code      int
	ExitCode  int
	Output    string
	Signal    string
	TimedOut  bool
	Truncated bool
	Duration  time.Duration
	Failure   string
}

// boundedBuffer never grows beyond limit, while reporting successful writes so
// os/exec continues draining both stdout and stderr without deadlocking a child.
type boundedBuffer struct {
	mu        sync.Mutex
	data      []byte
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	remaining := b.limit - len(b.data)
	if remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	if remaining < len(p) {
		b.truncated = true
	}
	return n, nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return NormalizeUTF8(strings.TrimSpace(string(b.data)))
}

func (b *boundedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

func ExecuteCommand(command string, timeout time.Duration) (int, string) {
	result := ExecuteScriptDetailed(context.Background(), []string{"-c", command}, timeout, DefaultOutputLimit)
	return result.Code, result.Output
}

func ExecuteScript(args []string, timeout time.Duration) (int, string) {
	result := ExecuteScriptDetailed(context.Background(), args, timeout, DefaultOutputLimit)
	return result.Code, result.Output
}

// ExecuteScriptDetailed executes bash in its own process group (on Unix), caps
// retained output and normalizes every non 0/1 result into StatusUnknown.
func ExecuteScriptDetailed(parent context.Context, args []string, timeout time.Duration, outputLimit int) ExecutionResult {
	started := time.Now()
	if outputLimit <= 0 {
		outputLimit = DefaultOutputLimit
	}
	ctx := parent
	cancel := func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, timeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()

	result := ExecutionResult{Code: types.StatusUnknown, ExitCode: -1}
	if len(args) == 0 {
		result.Failure = "empty script command"
		result.Duration = time.Since(started)
		return result
	}
	cmd := Exec(ctx, "/bin/bash", args...)
	buffer := &boundedBuffer{limit: outputLimit}
	cmd.Stdout = buffer
	cmd.Stderr = buffer
	err := cmd.Run()
	result.Duration = time.Since(started)
	result.Output = buffer.String()
	result.Truncated = buffer.Truncated()

	if err == nil {
		result.Code = types.StatusOK
		result.ExitCode = types.StatusOK
		return result
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		result.TimedOut = true
		result.Failure = fmt.Sprintf("timeout after %s", timeout)
	} else if errors.Is(ctx.Err(), context.Canceled) {
		result.Failure = "execution canceled"
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		result.Signal = exitSignal(exitErr)
		result.ExitCode = exitErr.ExitCode()
		if code := result.ExitCode; definitiveScriptFault(code, result.Signal, ctx.Err()) {
			result.Code = types.StatusError
		} else if result.Signal != "" && result.Failure == "" {
			result.Failure = "script terminated by signal " + result.Signal
		} else if code == types.StatusUnknown && result.Failure == "" {
			if reason, ok := StructuredScriptFailure(result.Output); ok {
				result.Failure = reason
			} else {
				result.Failure = "script reported execution error (exit 2)"
			}
		} else if result.Failure == "" {
			result.Failure = fmt.Sprintf("unexpected exit code %d", code)
		}
	} else if result.Failure == "" {
		result.Failure = err.Error()
	}
	if result.Output == "" && result.Failure != "" {
		result.Output = result.Failure
	}
	return result
}

func definitiveScriptFault(exitCode int, signal string, contextErr error) bool {
	return exitCode == types.StatusError && signal == "" && contextErr == nil
}

const scriptFailurePrefix = "2，命令执行失败，具体原因："

// StructuredScriptFailure accepts only the scripts' single-line exit-2
// protocol. Arbitrary stdout/stderr is never copied into execution JSON.
func StructuredScriptFailure(output string) (string, bool) {
	line := strings.TrimSpace(output)
	if line == "" || strings.ContainsAny(line, "\r\n") || !strings.HasPrefix(line, scriptFailurePrefix) {
		return "", false
	}
	reason := strings.TrimSpace(strings.TrimPrefix(line, scriptFailurePrefix))
	if reason == "" {
		return "", false
	}
	for _, value := range reason {
		if unicode.IsControl(value) {
			return "", false
		}
	}
	reason = RedactTextLimit(reason, 1024)
	return reason, true
}
