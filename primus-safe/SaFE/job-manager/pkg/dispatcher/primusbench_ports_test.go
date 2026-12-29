package dispatcher

import (
	"strconv"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
)

func TestAllocatePrimusBenchStagePorts(t *testing.T) {
	workload := &v1.Workload{Spec: v1.WorkloadSpec{Env: map[string]string{}}}
	ports := map[int]struct{}{24567: {}}
	if err := allocatePrimusBenchStagePorts(workload, ports); err != nil {
		t.Fatal(err)
	}
	names := []string{
		common.PrimusBenchModelMasterPort,
		common.PrimusBenchAllReduceMasterPort,
		common.PrimusBenchAllToAllMasterPort,
		common.PrimusBenchPerftestMasterPort,
		common.PrimusBenchPerftestDataPort,
		common.PrimusBenchStressMasterPort,
	}
	seen := map[int]struct{}{24567: {}}
	for _, name := range names {
		port, err := strconv.Atoi(workload.Spec.Env[name])
		if err != nil || port < 20000 || port >= 30000 {
			t.Fatalf("invalid %s=%q", name, workload.Spec.Env[name])
		}
		if _, duplicate := seen[port]; duplicate {
			t.Fatalf("duplicate stage port %d", port)
		}
		seen[port] = struct{}{}
	}
}
