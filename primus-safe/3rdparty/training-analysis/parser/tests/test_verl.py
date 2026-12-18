import json
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(__file__)))
from rules import RuleEngine
from test_rules import record


class VerlTests(unittest.TestCase):
    def parse(self, text):
        return [o for o in RuleEngine().analyze(record(text)) if o.get('framework') == 'verl']

    def test_real_records_and_all_native_fields(self):
        with open(os.path.join(os.path.dirname(__file__), 'verl_samples.json'), encoding='utf-8') as f:
            samples = json.load(f)
        plain = self.parse(samples['step1'])
        train = next(o for o in plain if o['metricKind'] == 'train')['metrics']
        self.assertEqual(train['step'], 1)
        self.assertIn('training/off_policy/trajectory_staleness_worst/min', train)
        self.assertGreater(len(train), 75)
        parsed = self.parse(samples['step100'])
        self.assertEqual({o['metricKind'] for o in parsed}, {'train','eval','checkpoint'})
        val = next(o for o in parsed if o['metricKind']=='eval')['metrics']
        self.assertEqual(val['step'],100)
        self.assertAlmostEqual(val['val-core/openai/gsm8k/acc/mean@1'],0.000758150113722517)
        for name in ['queue_summary','queue_operations','storage_operations','storage_summary']:
            self.assertTrue(self.parse(samples[name]), name)

    def test_arbitrary_steps_datasets_order_and_zero(self):
        line = '\x1b[36m(TaskRunnerV1 pid=44, ip=10.0.0.1)\x1b[0m step:713 - actor/loss:-2.3e-5 - val-core/custom-set/acc/mean@8:0 - training/global_step:713 - training/epoch:3'
        result = self.parse(line)
        self.assertEqual(result[0]['metrics']['step'],713)
        self.assertEqual(result[0]['process'],'pid=44, ip=10.0.0.1')
        self.assertEqual(result[1]['metrics']['val-core/custom-set/acc/mean@8'],0)
        result = self.parse('step:0 - val-core/new/score/mean@1:0.5')
        self.assertEqual([o['metricKind'] for o in result],['eval'])
        self.assertFalse(self.parse('step:4 - training/global_step:5 - actor/loss:1'))

    def test_operations_keep_native_keys_and_instances(self):
        text = '(SimpleStorageUnit pid=12) Per-operation statistics: GET_DATA: min_time=0s, req/min=1.2, max_time=2e-3s, req_count=3, avg_time=0.001s; PUT_DATA: req_count=0, req/min=0, avg_time=0s, max_time=0s, min_time=0s [repeated 6x across cluster]'
        result = self.parse(text)
        self.assertEqual(len(result),2)
        self.assertEqual(result[0]['operation'],'GET_DATA')
        self.assertEqual(result[0]['metrics']['req_count'],3)
        self.assertEqual(result[1]['metrics']['req_count'],0)
        self.assertEqual(self.parse(text.replace('pid=12','pid=13'))[0]['process'],'pid=13')

    def test_checkpoint_is_not_success_and_no_fixed_step(self):
        for step in [7,1031]:
            text = f'(TaskRunnerV1 pid=7) Saving checkpoint to /ckpts/experiment/global_step_{step}'
            result = RuleEngine().analyze(record(text))
            self.assertEqual(len(result),1)
            self.assertEqual(result[0]['metricKind'],'checkpoint')
            self.assertEqual(result[0]['metrics']['step'],step)
            self.assertNotEqual(result[0]['rule'],'checkpoint-saved')

    def test_multiline_record_preserves_steps_and_checkpoint_parts(self):
        result = self.parse('\n'.join([
            '(TaskRunnerV1 pid=7) step:712 - actor/loss:0.2',
            '(TaskRunnerV1 pid=7) Saving checkpoint to /ckpts/global_step_713',
            '(TaskRunnerV1 pid=7) step:713 - actor/loss:0.1 - timing_s/save_checkpoint:1.2',
        ]))
        self.assertEqual([o['metrics']['step'] for o in result if o['metricKind'] == 'train'], [712, 713])
        self.assertEqual(len([o for o in result if o['metricKind'] == 'checkpoint']), 2)

    def test_invalid_numbers_and_unrelated_logs(self):
        self.assertFalse(self.parse('step:3 - latency:4'))
        self.assertFalse(self.parse('random Per-operation statistics: GET_DATA: req_count: 4'))
        result=self.parse('step:3 - actor/loss:1e999 - actor/lr:2e-6 - training/global_step:3')
        self.assertNotIn('actor/loss',result[0]['metrics'])
        self.assertFalse(self.parse('step:9007199254740992 - actor/loss:1'))

    def test_slime_and_megatron_regression(self):
        engine=RuleEngine()
        slime=engine.analyze(record("step 12: {'train/step': 12, 'train/loss': -0.1}"))
        self.assertEqual(slime[0]['metrics']['train/step'],12)
        self.assertNotIn('framework',slime[0])
        for text in ["rollout 3: {'rollout/reward': 0.1}", "perf 3: {'perf/train': 1}", "eval 3: {'eval/acc': 0.2}"]:
            self.assertTrue(engine.analyze(record(text)))
        self.assertEqual(engine.analyze(record('iteration 4 / 100 | lm loss: 1.5'))[0]['metrics']['iteration'],4)
