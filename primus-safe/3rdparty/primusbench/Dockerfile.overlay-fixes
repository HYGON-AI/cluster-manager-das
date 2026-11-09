FROM primus-safe/primusbench-runtime:primusbench-runtime-report-storage-20260912190000
USER root
COPY hcu/runner.py /opt/primusbench/hcu/runner.py
COPY hcu/entrypoint.py /opt/primusbench/hcu/entrypoint.py
RUN python3 -m py_compile /opt/primusbench/hcu/runner.py /opt/primusbench/hcu/entrypoint.py && chown 10001:10001 /opt/primusbench/hcu/runner.py /opt/primusbench/hcu/entrypoint.py
USER 10001:10001
