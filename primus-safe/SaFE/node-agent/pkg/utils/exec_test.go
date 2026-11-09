// Modified by Hygon Information Technology Co., Ltd., 2026.

// Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

package utils

import (
	"context"
	"testing"
	"unicode/utf8"
)

func TestStructuredScriptFailureAcceptsOnlyStrictSingleLineProtocol(t *testing.T) {
	reason, ok := StructuredScriptFailure("2，命令执行失败，具体原因：hy-smi 不可用")
	if !ok || reason != "hy-smi 不可用" {
		t.Fatalf("valid structured reason rejected: %q %t", reason, ok)
	}
	for _, value := range []string{
		"任意原始输出",
		"2，命令执行失败，具体原因：第一行\n第二行",
		"2，命令执行失败，具体原因：",
	} {
		if reason, ok := StructuredScriptFailure(value); ok {
			t.Fatalf("unsafe output accepted: %q", reason)
		}
	}
	reason, ok = StructuredScriptFailure("2，命令执行失败，具体原因：token=secret")
	if !ok || reason != "[REDACTED]" {
		t.Fatalf("credential marker was not redacted: %q %t", reason, ok)
	}
}

func TestBoundedBufferNormalizesPartialUTF8AtByteLimit(t *testing.T) {
	buffer := &boundedBuffer{limit: 2}
	if _, err := buffer.Write([]byte("\u4e2d")); err != nil {
		t.Fatal(err)
	}
	if output := buffer.String(); !utf8.ValidString(output) {
		t.Fatalf("bounded command output is invalid UTF-8: %q", output)
	}
	if !buffer.Truncated() {
		t.Fatal("bounded buffer did not report its byte truncation")
	}
}

func TestExitOneIsFaultOnlyWithoutTimeoutCancellationOrSignal(t *testing.T) {
	if !definitiveScriptFault(1, "", nil) {
		t.Fatal("plain exit 1 was not classified as a fault")
	}
	for _, tc := range []struct {
		name   string
		signal string
		err    error
	}{
		{name: "timeout", err: context.DeadlineExceeded},
		{name: "canceled", err: context.Canceled},
		{name: "signal", signal: "killed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if definitiveScriptFault(1, tc.signal, tc.err) {
				t.Fatal("execution failure was misclassified as a real fault")
			}
		})
	}
}
