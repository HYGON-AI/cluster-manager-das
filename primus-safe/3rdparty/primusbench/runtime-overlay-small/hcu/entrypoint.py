#!/usr/bin/env python3
"""Single Workload PrimusBench runner with isolated sequential stages."""
from __future__ import annotations
import argparse, hashlib, tempfile, json, multiprocessing as mp, os, signal, sys, time, uuid
from pathlib import Path
if __package__ in (None, ""):
 sys.path.insert(0,str(Path(__file__).resolve().parents[1])); from hcu.protocol import *; from hcu.runner import run_health,run_network,run_compute,run_storage,run_model
else:
 from .protocol import *
 from .runner import run_health,run_network,run_compute,run_storage,run_model
DEFAULT_ROOT=Path("/public/home/zhaoyu/primusbench-results")
TIMEOUT_ENV={"health":"PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS","network":"PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS","compute":"PRIMUSBENCH_COMPUTE_TIMEOUT_SECONDS","storage":"PRIMUSBENCH_STORAGE_TIMEOUT_SECONDS","model":"PRIMUSBENCH_MODEL_TIMEOUT_SECONDS"}

def cli():
 p=argparse.ArgumentParser(); p.add_argument("--suites",default=os.getenv("PRIMUSBENCH_SUITES","health")); p.add_argument("--workspace",default=os.getenv("PRIMUSBENCH_WORKSPACE","")); p.add_argument("--job-uid",default=os.getenv("PRIMUSBENCH_JOB_UID","")); p.add_argument("--model-case",default=os.getenv("MODEL_CASE","")); p.add_argument("--model-source",default=os.getenv("MODEL_SOURCE","case")); p.add_argument("--model-script",default=os.getenv("MODEL_SCRIPT_PATH","")); p.add_argument("--result-root",type=Path,default=Path(os.getenv("PRIMUSBENCH_RESULT_ROOT",os.getenv("PRIMUSBENCH_RESULTS_ROOT",str(DEFAULT_ROOT))))); return p
def _stage_worker(stage,args,logdir,outfile):
 try:
  os.setsid(); logdir.mkdir(parents=True,exist_ok=True)
  if stage=="health": r=run_health(log_dir=logdir)
  elif stage=="network": r=run_network(log_dir=logdir)
  elif stage=="compute": r=[run_compute(log_path=logdir/"compute.log")]
  elif stage=="storage": r=[run_storage(log_path=logdir/"storage.log")]
  elif stage=="model": r=[run_model(case_id=args.model_case,source=args.model_source,script_path=args.model_script,catalog_path=Path(os.getenv("PRIMUSBENCH_MODEL_CATALOG",str(Path(__file__).with_name("model_cases.json")))),threshold_path=Path(os.getenv("PRIMUSBENCH_MODEL_THRESHOLDS",str(Path(__file__).with_name("thresholds.json")))),log_path=logdir/"model-training.log")]
  else: r=[]
  outfile.write_text(json.dumps([x.to_dict() for x in r],ensure_ascii=False),encoding="utf-8")
 except BaseException as e:
  outfile.write_text(json.dumps([CheckResult(stage+".execution",stage,Status.FAILED,str(e),started_at=utc_now(),finished_at=utc_now()).to_dict()],ensure_ascii=False),encoding="utf-8")
def _cleanup_storage_test_file(output: Path, rank: int) -> None:
 # Automatically allocated sparse files are temporary artifacts. Never remove
 # a caller-provided PRIMUSBENCH_STORAGE_FILE path.
 if os.environ.get("PRIMUSBENCH_STORAGE_FILE", "").strip():
  return
 candidate=output / "logs" / f"rank-{rank}" / "storage" / "storage-test.bin"
 try:
  candidate.unlink()
 except FileNotFoundError:
  pass
 except OSError:
  # Cleanup is best effort; the storage result and log remain authoritative.
  pass

def _from_json(path,stage):
 try:
  vals=json.loads(path.read_text(encoding="utf-8")); return [CheckResult(name=v.get("name",stage),suite=v.get("suite",stage),status=Status(v.get("status","FAILED")),summary=v.get("summary",""),metrics=v.get("metrics",{}),evidence=v.get("evidence",[]),log_path=v.get("log_path"),started_at=v.get("started_at"),finished_at=v.get("finished_at")) for v in vals]
 except Exception as e: return [CheckResult(stage+".execution",stage,Status.FAILED,f"invalid stage result: {e}",started_at=utc_now(),finished_at=utc_now())]
def run_stage(stage,args,output,rank):
 started=utc_now(); timeout=int(os.getenv(TIMEOUT_ENV[stage],"0") or "0"); timeout=max(timeout,1)
 logdir=output/"logs"/f"rank-{rank}"/stage; outfile=output / (".stage-" + stage + f"-{rank}.json")
 proc=mp.Process(target=_stage_worker,args=(stage,args,logdir,outfile),daemon=False); proc.start(); deadline=time.monotonic()+timeout
 while proc.is_alive() and time.monotonic()<deadline: proc.join(0.5)
 if proc.is_alive():
  try: os.killpg(proc.pid,signal.SIGTERM)
  except ProcessLookupError: pass
  proc.join(10)
  if proc.is_alive():
   try: os.killpg(proc.pid,signal.SIGKILL)
   except ProcessLookupError: pass
   proc.join(5)
  _cleanup_storage_test_file(output, rank)
  return [CheckResult(stage,stage,Status.TIMEOUT,f"{stage} stage exceeded {timeout}s; process cleanup grace 10s",started_at=started,finished_at=utc_now())]
 if proc.exitcode!=0:
  _cleanup_storage_test_file(output, rank)
  return [CheckResult(stage,stage,Status.FAILED,f"stage exited with code {proc.exitcode}",started_at=started,finished_at=utc_now())]
 results=_from_json(outfile,stage)
 _cleanup_storage_test_file(output, rank)
 return results
def _aggregate(results):
 if any(x.status is Status.TIMEOUT for x in results): return Status.TIMEOUT
 if any(x.status is Status.FAILED for x in results): return Status.FAILED
 return Status.SUCCEEDED
def _attempt_id():
 return safe_segment(os.getenv("PRIMUSBENCH_ATTEMPT_ID") or f"attempt-{os.getenv('DISPATCH_COUNT','1')}", "attemptID")

def _execution_output(root, rank):
 ensure_directory(root)
 if not os.getenv("PRIMUSBENCH_ATTEMPT_ID"):
  return root, None
 marker=root/"current-run"
 if rank == 0:
  epoch=uuid.uuid4().hex
  output=root/"runs"/epoch
  ensure_directory(output)
  fd,tmp=tempfile.mkstemp(prefix=".current-run-",dir=str(root))
  try:
   with os.fdopen(fd,"w") as stream:
    stream.write(epoch+"\n"); stream.flush(); os.fsync(stream.fileno())
   os.chmod(tmp,0o644); os.replace(tmp,marker)
  finally:
   if os.path.exists(tmp): os.unlink(tmp)
  return output,epoch
 deadline=time.monotonic()+max(int(os.getenv("PRIMUSBENCH_RESULT_WAIT_SECONDS","900") or "900"),1)
 while time.monotonic()<deadline:
  try:
   epoch=safe_segment(marker.read_text().strip(),"executionAttemptID")
   output=root/"runs"/epoch
   if output.is_dir(): return output,epoch
  except FileNotFoundError:
   pass
  time.sleep(1)
 raise InputError("controller execution directory was not published before timeout")

def _config_fingerprint(args, suites, nodes):
 config={"arguments":{k:str(v) for k,v in vars(args).items()},"suites":list(suites),"nodes":nodes}
 return hashlib.sha256(json.dumps(config,sort_keys=True,separators=(",",":")).encode()).hexdigest()

def _collect_nodes(output, nodes, attempt, epoch, fingerprint):
 reports=[]
 for rank in range(nodes):
  path=output/"nodes"/f"rank-{rank}.json"
  try:
   if path.stat().st_size > MAX_NODE_BYTES: raise ValueError("node result exceeds size limit")
   node=json.loads(path.read_text(encoding="utf-8"))
   if not isinstance(node,dict) or node.get("nodeRank") != rank: raise ValueError("node rank mismatch")
   if epoch is not None:
    expected={"attemptID":attempt,"executionAttemptID":epoch,"configFingerprint":fingerprint}
    if any(node.get(k)!=v for k,v in expected.items()): raise ValueError("node execution identity mismatch")
   if node.get("status") not in {x.value for x in Status}: raise ValueError("invalid node status")
   results=node.get("results")
   if not isinstance(results,list) or not results or any(not isinstance(x,dict) or x.get("status") not in {v.value for v in Status} for x in results): raise ValueError("invalid or empty node results")
   reports.append(node)
  except FileNotFoundError:
   reports.append({"nodeRank":rank,"status":Status.TIMEOUT.value,"results":[],"error":"node result timed out"})
  except (ValueError,TypeError,OSError) as error:
   reports.append({"nodeRank":rank,"status":Status.FAILED.value,"results":[],"error":str(error)})
 return reports

def main(argv=None):
 args=cli().parse_args(argv); started=utc_now(); raw_rank=os.getenv("NODE_RANK",os.getenv("RANK")); nodes=int(os.getenv("NNODES","1"));
 if nodes > 1 and raw_rank is None: raise InputError("NODE_RANK or RANK is required for multi-node PrimusBench")
 rank=int(raw_rank or "0"); workspace=safe_segment(args.workspace,"workspace"); job=safe_segment(args.job_uid,"job_uid"); attempt=_attempt_id(); attempt_root=result_root(args.result_root,workspace,job)/attempt; suites=parse_suites(args.suites); fingerprint=_config_fingerprint(args,suites,nodes); output,epoch=_execution_output(attempt_root,rank); all_results=[]
 for stage in suites:
  stage_results=run_stage(stage,args,output,rank); all_results.extend(stage_results); print(json.dumps({"stage":stage,"status":_aggregate(stage_results).value},separators=(",",":")),flush=True)
 node={"jobUID":job,"attemptID":attempt,"nodeRank":rank,"nodeName":os.getenv("NODE_NAME",os.getenv("HOSTNAME","unknown")),"status":_aggregate(all_results).value,"startedAt":started,"finishedAt":utc_now(),"results":[x.to_dict() for x in all_results]}
 if epoch is not None: node.update(executionAttemptID=epoch,configFingerprint=fingerprint)
 write_json_0644(output/"nodes"/f"rank-{rank}.json",node,MAX_NODE_BYTES)
 if rank!=0: return 0
 wait_seconds=max(int(os.getenv("PRIMUSBENCH_RESULT_WAIT_SECONDS","900") or "900"),1)
 deadline=time.monotonic()+wait_seconds
 while nodes>1 and time.monotonic()<deadline:
  missing=[r for r in range(nodes) if not (output/"nodes"/f"rank-{r}.json").exists()]
  if not missing: break
  time.sleep(1)
 reports=_collect_nodes(output,nodes,attempt,epoch,fingerprint)
 stages=[]
 for stage in suites:
  vals=[x for n in reports for x in n.get("results",[]) if x.get("suite")==stage]
  statuses=[x.get("status") for x in vals]+[n.get("status") for n in reports if n.get("error")]
  status=Status.TIMEOUT.value if Status.TIMEOUT.value in statuses else (Status.FAILED.value if Status.FAILED.value in statuses else Status.SUCCEEDED.value)
  entry={"name":stage,"status":status,"results":vals}
  if stage=="model":
   try:
    groups=json.loads(os.getenv("PRIMUSBENCH_MODEL_NODE_GROUPS",os.getenv("PRIMUSBENCH_NODE_GROUPS","[]")));
    if groups: entry["groups"]=[{"groupId":str(i),"nodes":g,"status":status} for i,g in enumerate(groups)]
   except Exception: pass
  stages.append(entry)
 def compact_node(node):
  compact={"nodeRank":node.get("nodeRank"),"nodeName":node.get("nodeName"),"status":node.get("status"),"error":node.get("error"),"results":[]}
  for result in node.get("results",[]):
   entry={k:result.get(k) for k in ("name","suite","status","summary","log_path","started_at","finished_at") if result.get(k) is not None}
   m={k:v for k,v in (result.get("metrics") or {}).items() if k in ("tflops","throughput") and isinstance(v,(int,float)) and not isinstance(v,bool)}
   if m: entry["metrics"]=m
   compact["results"].append(entry)
  return compact
 report={"schemaVersion":"primusbench.result","jobUID":job,"attemptID":attempt,"status":Status.FAILED.value if any(x["status"] in (Status.FAILED.value,Status.TIMEOUT.value) for x in stages) else Status.SUCCEEDED.value,"startedAt":started,"finishedAt":utc_now(),"stages":stages,"nodes":[compact_node(n) for n in reports],"retentionPolicy":"manual-delete"}
 try:
  write_json_0644(output/"report.json",report,MAX_REPORT_BYTES)
 except InputError:
  fallback={"schemaVersion":"primusbench.result","jobUID":job,"attemptID":attempt,"status":report["status"],"startedAt":started,"finishedAt":utc_now(),"stages":[{"name":x["name"],"status":x["status"]} for x in stages],"nodes":[{"nodeRank":n.get("nodeRank"),"nodeName":n.get("nodeName"),"status":n.get("status"),"error":n.get("error")} for n in reports],"retentionPolicy":"manual-delete"}
  write_json_0644(output/"report.json",fallback,MAX_REPORT_BYTES)
 # Keep the controller/API flat report contract; only validated current-run nodes are published.
 if output != attempt_root:
  for node in reports: write_json_0644(attempt_root/"nodes"/f"rank-{node['nodeRank']}.json",node,MAX_NODE_BYTES)
  published=json.loads((output/"report.json").read_text(encoding="utf-8"))
  write_json_0644(attempt_root/"report.json",published,MAX_REPORT_BYTES)
 print(make_sentinel(report,attempt_root/"report.json"),flush=True); return 1 if report["status"]==Status.FAILED.value else 0
if __name__=="__main__": raise SystemExit(main())
