import os, subprocess, tempfile, unittest
from pathlib import Path
from primusbench.hcu.runner import _mpi_host_script, _parse_rccl_table, run_network

class NetworkMPITest(unittest.TestCase):
    def test_mpi_script_initializes_every_remote_rank(self):
        with tempfile.TemporaryDirectory() as d:
            script = Path(d) / 'mpi-host-run.sh'
            _mpi_host_script(script, ['m09r2n09', 'm09r2n10'], 8)
            text = script.read_text(encoding='utf-8')
            self.assertIn('mpirun -np "$np" -H "$hosts" --bind-to none bash -lc', text)
            remote = text.split("bash -lc '", 1)[1]
            self.assertIn('source /etc/profile.d/modules.sh', remote)
            self.assertIn('module load app/rccl/tests', remote)
            self.assertIn('export NCCL_IB_DISABLE=0', remote)
            self.assertIn('exec "$1" -b 1M -e 2G -f 2 -g 1', remote)


    def test_parse_max_bandwidth_columns(self):
        text = '# size count type redop time algbw busbw #wrong\n1048576 1 float sum 1 120 74 0\n2097152 1 float sum 1 130 80 0\n'
        self.assertEqual(_parse_rccl_table(text), {'maxAlgbwGBps':130.0,'maxBusbwGBps':80.0,'maxAlgbwMessageBytes':2097152,'maxBusbwMessageBytes':2097152})
    def test_serial_collectives_and_marker(self):
        old = dict(os.environ)
        staged_key = Path('/tmp/primusbench-id_rsa')
        try:
            with tempfile.TemporaryDirectory() as d:
                source_key = Path(d) / 'id_rsa'
                source_key.write_text('test-private-key', encoding='utf-8')
                os.chmod(source_key, 0o440)
                os.environ.update(PRIMUSBENCH_ASSIGNED_HCU_COUNT='8', NNODES='1', NODE_RANK='0', PRIMUSBENCH_MPI_HOSTS='m09r2n10', PRIMUSBENCH_MPI_LAUNCHER_HOST='m09r2n10', PRIMUSBENCH_HOST_SSH_KEY=str(source_key))
                seen = []
                def fake(argv, **kwargs):
                    seen.append(argv)
                    out = '# size count type redop time algbw busbw #wrong\n1048576 1 float sum 1 120 74 0\n'
                    return subprocess.CompletedProcess(argv, 0, out, '')
                results = run_network(log_dir=Path(d)/'out/logs/rank-0/network', run=fake)
                self.assertEqual([r.name for r in results[:2]], ['rdma.rccl.all_reduce','rdma.rccl.all_to_all'])
                self.assertTrue((Path(d)/'out/mpi-hosts.txt').is_file())
                self.assertTrue(staged_key.is_file())
                self.assertEqual(staged_key.stat().st_mode & 0o777, 0o600)
                self.assertTrue(all(argv[argv.index('-i') + 1] == str(staged_key) for argv in seen[:2]))
        finally:
            staged_key.unlink(missing_ok=True)
            os.environ.clear(); os.environ.update(old)
