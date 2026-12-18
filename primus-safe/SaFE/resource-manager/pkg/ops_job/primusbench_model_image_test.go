package ops_job

import (
	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"testing"
)

func TestPrimusBenchModelImageSelection(t *testing.T) {
	job := &v1.OpsJob{}
	t.Setenv(primusBenchDefaultModelImageEnv, "")
	if got := primusBenchSelectedModelImage(job); got != "" {
		t.Fatalf("empty default changed legacy behavior: %q", got)
	}
	t.Setenv(primusBenchDefaultModelImageEnv, "  platform/model:py312  ")
	if got := primusBenchSelectedModelImage(job); got != "platform/model:py312" {
		t.Fatalf("default not selected: %q", got)
	}
	job.Spec.Env = map[string]string{"PRIMUSBENCH_MODEL_IMAGE": " user/model:release "}
	if got := primusBenchSelectedModelImage(job); got != "user/model:release" {
		t.Fatalf("user image must win: %q", got)
	}
	job.Spec.Env["PRIMUSBENCH_MODEL_IMAGE"] = " "
	if got := primusBenchSelectedModelImage(job); got != "platform/model:py312" {
		t.Fatalf("blank user image should use default: %q", got)
	}
}
