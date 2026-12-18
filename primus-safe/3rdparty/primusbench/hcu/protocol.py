"""Unified PrimusBench result protocol (single Workload)."""
from __future__ import annotations
import base64, hashlib, hmac, json, os, re, tempfile
from dataclasses import asdict, dataclass, field
from datetime import datetime, timezone
from enum import Enum
from pathlib import Path
from typing import Any
ALL_SUITES=("health","network","compute","storage","model")
MAX_REPORT_BYTES=64*1024; MAX_NODE_BYTES=4*1024*1024; MAX_SENTINEL_BYTES=12*1024
SAFE_SEGMENT=re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")
class Status(str,Enum):
 SUCCEEDED="SUCCEEDED"; HEALTHY="HEALTHY"; WARNING="WARNING"; SKIPPED="SKIPPED"; STOPPED="STOPPED"; FAILED="FAILED"; TIMEOUT="TIMEOUT"; NOT_RUN="NOT_RUN"; UNRATED="UNRATED"
@dataclass
class CheckResult:
 name:str; suite:str; status:Status; summary:str; metrics:dict[str,Any]=field(default_factory=dict); evidence:list[str]=field(default_factory=list); log_path:str|None=None; started_at:str|None=None; finished_at:str|None=None
 def to_dict(self):
  v=asdict(self); v["status"]=self.status.value; return {k:x for k,x in v.items() if x is not None}
class InputError(ValueError): pass
def utc_now(): return datetime.now(timezone.utc).isoformat(timespec="seconds")
def safe_segment(value,field_name):
 value=str(value).strip()
 if not SAFE_SEGMENT.fullmatch(value): raise InputError(f"{field_name} contains an invalid path segment")
 return value
def parse_suites(raw,*,has_model_inputs=True):
 vals=[str(x).strip().lower() for x in (raw.split(",") if isinstance(raw,str) else raw) if str(x).strip()]
 if not vals: raise InputError("at least one suite is required")
 if len(vals)!=len(set(vals)): raise InputError("duplicate suites are not allowed")
 bad=sorted(set(vals)-set(ALL_SUITES))
 if bad: raise InputError("unknown suites: "+", ".join(bad))
 selected=set(vals); return tuple(s for s in ALL_SUITES if s in selected)
def overall_status(results):
 st=[x.status for x in results]
 if any(x is Status.TIMEOUT for x in st): return Status.TIMEOUT
 if any(x is Status.FAILED for x in st): return Status.FAILED
 if any(x is Status.UNRATED for x in st): return Status.UNRATED
 return Status.SUCCEEDED
def result_root(base,workspace,job_uid):
 root=Path(base).resolve(); target=(root/safe_segment(workspace,"workspace")/safe_segment(job_uid,"job_uid")).resolve()
 if target.parent.parent!=root: raise InputError("result path escapes configured root")
 return target
def ensure_directory(path,mode=0o755): path.mkdir(parents=True,exist_ok=True); os.chmod(path,mode)
def write_json_0644(path,value,max_bytes):
 payload=json.dumps(value,ensure_ascii=False,sort_keys=True,indent=2).encode()
 if len(payload)>max_bytes: raise InputError(f"{path.name} exceeds size limit")
 ensure_directory(path.parent); fd,tmp=tempfile.mkstemp(prefix="."+path.name+".",dir=str(path.parent))
 try:
  with os.fdopen(fd,"wb") as f: f.write(payload); f.flush(); os.fsync(f.fileno())
  os.chmod(tmp,0o644); os.replace(tmp,path); os.chmod(path,0o644)
 finally:
  if os.path.exists(tmp): os.unlink(tmp)
def sign_report(report,key):
 canonical=json.dumps(report,ensure_ascii=False,sort_keys=True,separators=(",",":")).encode(); return hmac.new(key,canonical,hashlib.sha256).hexdigest()
def make_sentinel(report,report_path):
 compact={"schemaVersion":"primusbench.result","jobUID":report.get("jobUID"),"attemptID":report.get("attemptID"),"status":report.get("status"),"reportPath":str(report_path),"finishedAt":report.get("finishedAt")}
 encoded=base64.urlsafe_b64encode(json.dumps(compact,separators=(",",":")).encode()).decode(); value="PRIMUSBENCH_RESULT="+encoded
 if len(value.encode())>MAX_SENTINEL_BYTES: raise InputError("result sentinel exceeds size limit")
 return value
