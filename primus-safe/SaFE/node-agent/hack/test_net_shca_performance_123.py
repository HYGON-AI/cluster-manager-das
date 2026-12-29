from pathlib import Path
import re
import shlex
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "pkg" / "monitors" / "scripts" / "net_shca_performance_123.sh"


def bash_array(source: str, name: str) -> list[str]:
    match = re.search(rf"^{re.escape(name)}=\(([^\n]*)\)$", source, re.MULTILINE)
    if match is None:
        raise AssertionError(f"missing Bash array: {name}")
    return shlex.split(match.group(1))


class NetShcaPerformance123Test(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.source = SCRIPT.read_text(encoding="utf-8")

    def test_outbound_stalls_are_report_only_pressure_fields(self) -> None:
        self.assertEqual(
            ["outbound_stalled_reads", "outbound_stalled_writes"],
            bash_array(self.source, "pressure_fields"),
        )
        failure_fields = bash_array(self.source, "failure_fields")
        self.assertNotIn("outbound_stalled_reads", failure_fields)
        self.assertNotIn("outbound_stalled_writes", failure_fields)
        self.assertIn('if [[ -n "${pressure_field[$field]+x}" ]]; then', self.source)
        self.assertIn('pressure+=("${key}=[${values[$key]}]")', self.source)
        self.assertIn("outbound 性能压力仅报告", self.source)

    def test_other_fields_keep_the_persistent_nonzero_rule(self) -> None:
        self.assertEqual(
            {
                "pcie_internal_back_pressure",
                "pcie_read_stalled_due_to_no_read_engines",
                "rx_packet_buffer_full_port_1",
                "rd_crl_halt_time",
                "rd_data_halt_time",
                "wr_ctl_halt_time",
                "wr_data_halt_time",
            },
            set(bash_array(self.source, "failure_fields")),
        )
        self.assertIn('[ "$count" -eq "$samples" ] && failures+=', self.source)

    def test_topology_drift_is_a_detected_fault_not_an_execution_error(self) -> None:
        self.assertIn('fail "HCU 节点未发现 SHCA RDMA HCA"', self.source)
        self.assertIn('declare -A pressure_field expected_ports', self.source)
        self.assertIn('device_failures+=("第 ${round} 次采样时 SHCA 设备集合发生变化")', self.source)
        fault_gate = self.source.index('[ "${#device_failures[@]}" -eq 0 ] || fail')
        execution_gate = self.source.index('[ "${#errors[@]}" -eq 0 ] || command_failed')
        self.assertLess(fault_gate, execution_gate)


if __name__ == "__main__":
    unittest.main()
