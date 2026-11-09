package resources

import (
	"strings"
	"testing"

	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
)

func TestValidateTrainingNotificationRequest(t *testing.T) {
	tests := []struct {
		name     string
		req      view.TrainingNotificationRequest
		wantType string
		wantErr  bool
	}{
		{name: "feishu is auto detected", req: view.TrainingNotificationRequest{Enabled: true, Type: "webhook", WebhookURL: "https://open.feishu.cn/open-apis/bot/v2/hook/token", IntervalMinutes: 20}, wantType: "feishu"},
		{name: "generic webhook is accepted", req: view.TrainingNotificationRequest{Enabled: true, Type: "feishu", WebhookURL: "https://lxim.hygon.cn:10443/open/apigw/v1/bot/hook/messages/create?hook_token=redacted", IntervalMinutes: 20}, wantType: "webhook"},
		{name: "default interval", req: view.TrainingNotificationRequest{Enabled: true, WebhookURL: "https://example.com/hook"}, wantType: "webhook"},
		{name: "loopback host", req: view.TrainingNotificationRequest{Enabled: true, WebhookURL: "http://127.0.0.1/hook", IntervalMinutes: 20}, wantErr: true},
		{name: "link local host", req: view.TrainingNotificationRequest{Enabled: true, WebhookURL: "http://169.254.169.254/hook", IntervalMinutes: 20}, wantErr: true},
		{name: "unsupported channel", req: view.TrainingNotificationRequest{Enabled: true, Type: "wechat", WebhookURL: "https://example.com/hook", IntervalMinutes: 20}, wantErr: true},
		{name: "interval too short", req: view.TrainingNotificationRequest{Enabled: true, WebhookURL: "https://example.com/hook", IntervalMinutes: 4}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNotificationRequest(&tt.req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error=%v wantErr=%v", err, tt.wantErr)
			}
			if err == nil && tt.req.IntervalMinutes == 0 {
				t.Fatal("default interval was not applied")
			}
			if err == nil && tt.req.Type != tt.wantType {
				t.Fatalf("type=%q want=%q", tt.req.Type, tt.wantType)
			}
		})
	}
}

func TestNotificationNamesAreStableAndSafe(t *testing.T) {
	a := notificationName("train-a")
	if a != notificationName("train-a") || a == notificationName("train-b") {
		t.Fatal("notification name is not deterministic")
	}
	if !strings.HasPrefix(a, "tns-") || len(notificationSecretName(a)) > 63 {
		t.Fatalf("invalid generated names: %q", a)
	}
}
